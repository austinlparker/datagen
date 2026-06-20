package scenarios

import (
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// ntier models a RED-shaped n-tier web app: frontend -> checkout-api -> backend
// services -> Postgres/Redis, with an async Kafka order flow. Traffic is split
// across browse/cart/checkout flows (a Locust-style funnel).
type ntier struct {
	dims  model.Dimensions
	flows model.Weighted[string]
}

// Service / infra names shared across the topology.
const (
	svcFrontend  = "frontend"
	svcAPI       = "checkout-api"
	svcInventory = "inventory"
	svcPricing   = "pricing"
	svcCatalog   = "product-catalog"
	svcFulfill   = "fulfillment"
	dbNamespace  = "shop"
)

// NewNTier builds the n-tier scenario with default dimensions.
func NewNTier() Scenario {
	return &ntier{
		dims: model.DefaultDimensions(),
		flows: model.NewWeighted(
			[]string{"browse", "cart", "checkout"},
			[]float64{70, 20, 10},
		),
	}
}

func (n *ntier) Name() string { return "ntier-web" }
func (n *ntier) Description() string {
	return "N-tier web app: frontend -> checkout-api -> inventory/pricing/catalog -> Postgres/Redis + Kafka order flow"
}

// reqCtx is the per-request dimension bundle applied across the trace.
type reqCtx struct {
	user, session, region, pod string
	version                    model.Version
}

func (n *ntier) reqCtx(gc GenContext) reqCtx {
	return reqCtx{
		user:    n.dims.UserID(gc.Rand),
		session: fmt.Sprintf("sess_%08x", gc.Rand.Uint32()),
		region:  n.dims.Regions.Pick(gc.Rand),
		pod:     n.dims.Pod(gc.Rand),
		version: n.dims.Versions.Pick(gc.Rand),
	}
}

// decorate stamps the shared request dimensions on a span.
func (rc reqCtx) decorate(s *SpanB) *SpanB {
	return s.Attr(
		attribute.String(obssemconv.UserID, rc.user),
		attribute.String(obssemconv.SessionID, rc.session),
		attribute.String(obssemconv.CloudRegion, rc.region),
		attribute.String(obssemconv.ServiceVersion, rc.version.Tag),
		attribute.String(obssemconv.K8sPodName, rc.pod),
		attribute.String(obssemconv.K8sNamespaceName, dbNamespace),
	)
}

// errProb computes an effective error probability: base * intensity, plus the
// bad-version surcharge when that fault is active and this request hit the
// canary version.
func (rc reqCtx) errProb(gc GenContext, base float64) float64 {
	p := base * gc.ErrorMult()
	if rc.version.Bad {
		if intensity, on := gc.fault(FaultBadVersion); on {
			p += intensity
		}
	}
	return p
}

func (n *ntier) Generate(gc GenContext) *model.Trace {
	b := NewBuilder(gc, n.Name())
	rc := n.reqCtx(gc)
	switch n.flows.Pick(gc.Rand) {
	case "browse":
		return n.browse(b, gc, rc)
	case "cart":
		return n.cart(b, gc, rc)
	default:
		return n.checkout(b, gc, rc)
	}
}

// --- span construction helpers ---

func (n *ntier) httpServer(b *Builder, rc reqCtx, svc, method, route string, p50, p99 int) *SpanB {
	s := b.Span(svc, method+" "+route, model.KindServer, p50, p99)
	rc.decorate(s)
	return s.Attr(
		attribute.String(obssemconv.HTTPRequestMethod, method),
		attribute.String(obssemconv.HTTPRoute, route),
		attribute.String(obssemconv.URLPath, route),
		attribute.String(obssemconv.ServerAddress, svc),
		attribute.Int(obssemconv.HTTPResponseStatusCode, 200),
	)
}

func (n *ntier) httpClient(b *Builder, rc reqCtx, fromSvc, method, target string, p50, p99 int) *SpanB {
	s := b.Span(fromSvc, method, model.KindClient, p50, p99)
	rc.decorate(s)
	return s.Attr(
		attribute.String(obssemconv.HTTPRequestMethod, method),
		attribute.String(obssemconv.ServerAddress, target),
		attribute.Int(obssemconv.HTTPResponseStatusCode, 200),
	)
}

// dbSpan builds a Postgres client span, applying the db-slow fault multiplier.
func (n *ntier) dbSpan(b *Builder, gc GenContext, rc reqCtx, svc, op, table string, p50, p99 int) *SpanB {
	if intensity, on := gc.fault(FaultDBSlow); on {
		p50 = int(float64(p50) * (1 + intensity))
		p99 = int(float64(p99) * (1 + intensity))
	}
	s := b.Span(svc, op+" "+table, model.KindClient, p50, p99)
	rc.decorate(s)
	return s.Attr(
		attribute.String(obssemconv.DBSystemName, "postgresql"),
		attribute.String(obssemconv.DBNamespace, dbNamespace),
		attribute.String(obssemconv.DBOperationName, op),
		attribute.String(obssemconv.DBCollectionName, table),
		attribute.String(obssemconv.DBQuerySummary, op+" "+table),
		attribute.String(obssemconv.DBQueryText, fmt.Sprintf("%s * FROM %s WHERE ...", op, table)),
		attribute.Int(obssemconv.DBResponseRows, 1+gc.Rand.IntN(50)),
	)
}

func (n *ntier) cacheSpan(b *Builder, gc GenContext, rc reqCtx, svc, op string) (*SpanB, bool) {
	s := b.Span(svc, op, model.KindClient, 1, 6)
	rc.decorate(s)
	hit := gc.Rand.Float64() < 0.8
	s.Attr(
		attribute.String(obssemconv.DBSystemName, "redis"),
		attribute.String(obssemconv.DBOperationName, op),
		attribute.String(obssemconv.ServerAddress, "cache"),
		attribute.Bool("cache.hit", hit),
	)
	if !hit {
		s.Event("cache.miss")
	}
	return s, hit
}

// markHTTPError flips an HTTP span to a failed response and logs it.
func markHTTPError(s *SpanB, code int, errType, msg string) {
	s.SetAttr(attribute.Int(obssemconv.HTTPResponseStatusCode, code))
	s.Err(errType, msg)
	s.Log(model.SevError, msg, attribute.Int(obssemconv.HTTPResponseStatusCode, code))
}

// markSpanError marks a non-HTTP span (DB, messaging) as failed and logs it,
// without stamping an HTTP status code. Nil-safe so callers can pass a span that
// may not exist (e.g. a DB span skipped on a cache hit).
func markSpanError(s *SpanB, errType, msg string) {
	if s == nil {
		return
	}
	s.Err(errType, msg)
	s.Log(model.SevError, msg)
}

// --- flows ---

func (n *ntier) browse(b *Builder, gc GenContext, rc reqCtx) *model.Trace {
	product := n.dims.Products.Pick(gc.Rand)
	root := n.httpServer(b, rc, svcFrontend, "GET", "/products/{id}", 8, 60)
	root.Attr(attribute.String("app.product.id", product))

	feClient := n.httpClient(b, rc, svcFrontend, "GET", svcCatalog, 6, 50)
	catalog := n.httpServer(b, rc, svcCatalog, "GET", "/catalog/{id}", 5, 40)
	catalog.Attr(attribute.String("app.product.id", product))

	// A cache hit serves directly; only a miss falls through to the DB, so the
	// cache.hit dimension genuinely predicts latency and DB-call presence.
	cache, hit := n.cacheSpan(b, gc, rc, svcCatalog, "GET")
	var db *SpanB
	if hit {
		catalog.Child(cache)
	} else {
		db = n.dbSpan(b, gc, rc, svcCatalog, "SELECT", "products", 4, 30)
		catalog.Parallel().Child(cache, db)
	}
	feClient.Child(catalog)
	root.Child(feClient)

	// Occasional missing product -> 404 (not a server error, just not found).
	if gc.Chance(0.03) {
		catalog.SetAttr(attribute.Int(obssemconv.HTTPResponseStatusCode, 404))
		root.SetAttr(attribute.Int(obssemconv.HTTPResponseStatusCode, 404))
		root.Log(model.SevWarn, "product not found", attribute.String("app.product.id", product))
	} else if gc.Chance(rc.errProb(gc, 0.004)) {
		markSpanError(db, "db_query_error", "catalog query failed") // no-op on a cache hit
		markHTTPError(catalog, 500, "downstream_error", "catalog lookup failed")
		markHTTPError(root, 500, "downstream_error", "product page failed")
	} else if !hit {
		root.Log(model.SevDebug, "catalog cache miss served from db", attribute.String("app.product.id", product))
	}
	rootInfoLog(gc, root, "served product page")
	return b.Trace(root)
}

func (n *ntier) cart(b *Builder, gc GenContext, rc reqCtx) *model.Trace {
	root := n.httpServer(b, rc, svcFrontend, "POST", "/cart", 10, 80)
	feClient := n.httpClient(b, rc, svcFrontend, "POST", svcAPI, 8, 70)
	api := n.httpServer(b, rc, svcAPI, "POST", "/api/cart", 7, 60)

	inv := n.httpClient(b, rc, svcAPI, "GET", svcInventory, 6, 50)
	invSrv := n.httpServer(b, rc, svcInventory, "GET", "/inventory/{sku}", 5, 40)
	invDB := n.dbSpan(b, gc, rc, svcInventory, "SELECT", "stock", 4, 35)
	invSrv.Child(invDB)
	inv.Child(invSrv)

	write := n.dbSpan(b, gc, rc, svcAPI, "INSERT", "cart_items", 6, 50)
	api.Child(inv, write)
	feClient.Child(api)
	root.Child(feClient)

	if gc.Chance(rc.errProb(gc, 0.01)) {
		markSpanError(invDB, "deadlock", "stock row lock timeout")
		markHTTPError(invSrv, 500, "downstream_error", "inventory check failed")
		markHTTPError(api, 500, "downstream_error", "add to cart failed")
		markHTTPError(root, 500, "downstream_error", "add to cart failed")
	}
	rootInfoLog(gc, root, "added item to cart")
	return b.Trace(root)
}

func (n *ntier) checkout(b *Builder, gc GenContext, rc reqCtx) *model.Trace {
	product := n.dims.Products.Pick(gc.Rand)
	root := n.httpServer(b, rc, svcFrontend, "POST", "/checkout", 15, 120)
	root.Attr(attribute.String("app.product.id", product))

	feClient := n.httpClient(b, rc, svcFrontend, "POST", svcAPI, 12, 110)
	api := n.httpServer(b, rc, svcAPI, "POST", "/api/orders", 10, 100)
	api.Attr(attribute.String("app.product.id", product))

	// Parallel fan-out: inventory check, pricing, plus the order write and the
	// Kafka publish.
	invClient := n.httpClient(b, rc, svcAPI, "GET", svcInventory, 6, 50)
	invSrv := n.httpServer(b, rc, svcInventory, "GET", "/inventory/{sku}", 5, 45)
	invCache, invHit := n.cacheSpan(b, gc, rc, svcInventory, "GET")
	var invDB *SpanB
	if invHit {
		invSrv.Child(invCache)
	} else {
		invDB = n.dbSpan(b, gc, rc, svcInventory, "SELECT", "stock", 4, 40)
		invSrv.Parallel().Child(invCache, invDB)
	}
	invClient.Child(invSrv)

	priceClient := n.httpClient(b, rc, svcAPI, "GET", svcPricing, 5, 45)
	priceSrv := n.httpServer(b, rc, svcPricing, "GET", "/price/{sku}", 4, 35)
	priceDB := n.dbSpan(b, gc, rc, svcPricing, "SELECT", "prices", 3, 28)
	priceSrv.Child(priceDB)
	priceClient.Child(priceSrv)

	orderWrite := n.dbSpan(b, gc, rc, svcAPI, "INSERT", "orders", 8, 70)

	// Producer is thin and returns immediately (a Kafka send, ~2-15ms).
	publish := b.Span(svcAPI, "orders send", model.KindProducer, 2, 15)
	rc.decorate(publish)
	msgID := fmt.Sprintf("msg_%010x", gc.Rand.Uint64())
	publish.Attr(
		attribute.String(obssemconv.MessagingSystem, "kafka"),
		attribute.String(obssemconv.MessagingDestinationName, "orders"),
		attribute.String(obssemconv.MessagingOperationType, "send"),
		attribute.String(obssemconv.MessagingMessageID, msgID),
	)

	api.Parallel().Child(invClient, priceClient, orderWrite, publish)
	feClient.Child(api)
	root.Child(feClient)

	// Fulfillment runs asynchronously AFTER the request returns: a SEPARATE
	// trace, linked back to the producer, starting some lag later. This keeps the
	// synchronous checkout latency honest (it isn't inflated by consumer time).
	consume := b.Span(svcFulfill, "orders process", model.KindConsumer, 20, 200)
	rc.decorate(consume)
	consume.Attr(
		attribute.String(obssemconv.MessagingSystem, "kafka"),
		attribute.String(obssemconv.MessagingDestinationName, "orders"),
		attribute.String(obssemconv.MessagingOperationType, "process"),
		attribute.String(obssemconv.MessagingMessageID, msgID),
	)
	consume.Child(n.dbSpan(b, gc, rc, svcFulfill, "UPDATE", "orders", 6, 55))
	consume.LinkTo(publish)
	b.Async(consume, publish, time.Duration(50+gc.Rand.IntN(300))*time.Millisecond)

	// Error injection with propagation up the trace.
	switch {
	case gc.Chance(rc.errProb(gc, 0.008)):
		// payment/order write failure
		markSpanError(orderWrite, "constraint_violation", "duplicate order id")
		markHTTPError(api, 500, "order_write_failed", "could not persist order")
		markHTTPError(root, 500, "order_write_failed", "checkout failed")
	case gc.Chance(rc.errProb(gc, 0.006)):
		markSpanError(invDB, "timeout", "stock query timed out") // no-op on a cache hit
		markHTTPError(invSrv, 503, "downstream_error", "inventory unavailable")
		markHTTPError(invClient, 503, "downstream_error", "inventory unavailable")
		markHTTPError(api, 503, "downstream_error", "inventory unavailable")
		markHTTPError(root, 503, "downstream_error", "checkout failed")
	default:
		rootInfoLog(gc, root, "order placed")
	}
	return b.Trace(root)
}

// rootInfoLog emits a realistic, mostly-INFO success log on the root span.
func rootInfoLog(gc GenContext, root *SpanB, msg string) {
	if root.Failed() {
		return
	}
	switch {
	case gc.Chance(0.6):
		root.Log(model.SevInfo, msg)
	case gc.Chance(0.05):
		root.Log(model.SevWarn, msg+" (elevated latency)")
	}
}
