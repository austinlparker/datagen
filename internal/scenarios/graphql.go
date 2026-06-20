package scenarios

import (
	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// graphql models a GraphQL gateway resolving a feed query. The realism payload
// is the N+1 anti-pattern: a list resolver fetches N posts, then per-item author
// resolvers each issue their own DB query (N+1). ~30% of requests use a
// dataloader that batches authors into one query (the good path), so the trace
// shape — and latency — visibly depends on the dataloader dimension. The list
// size (and thus span count) scales with the "width" knob param.
type graphql struct {
	dims model.Dimensions
}

const (
	svcGraphQL = "graphql-gateway"
	svcUsers   = "users-service"
	svcPosts   = "posts-service"
)

// NewGraphQL builds the GraphQL N+1 scenario.
func NewGraphQL() Scenario { return &graphql{dims: model.DefaultDimensions()} }

func (g *graphql) Name() string { return "graphql-gateway" }
func (g *graphql) Description() string {
	return "GraphQL gateway with the N+1 anti-pattern: feed query -> list resolver (N posts) -> per-item author resolvers -> DB. ~30% use a batching dataloader. Param 'width' = feed size (default ~10-80)."
}

func (g *graphql) Generate(gc GenContext) *model.Trace {
	b := NewBuilder(gc, g.Name())
	region := g.dims.Regions.Pick(gc.Rand)
	ver := g.dims.Versions.Pick(gc.Rand)
	user := g.dims.UserID(gc.Rand)
	n := gc.Width(10, 70, 6, 2000) // feed size

	root := serverSpan(b, svcGraphQL, "POST", "/graphql", 4, 20)
	root.Attr(
		attribute.String(obssemconv.GraphQLOperationName, "GetFeed"),
		attribute.String(obssemconv.GraphQLOperationType, "query"),
		attribute.String(obssemconv.UserID, user),
		attribute.String(obssemconv.CloudRegion, region),
		attribute.String(obssemconv.ServiceVersion, ver.Tag),
		attribute.Int("graphql.feed.size", n),
	)

	resolveFeed := b.Span(svcGraphQL, "resolve Query.feed", model.KindInternal, 2, 10)
	resolveFeed.Attr(attribute.String(obssemconv.GraphQLFieldName, "feed"))
	root.Child(resolveFeed)

	// List query: fetch N posts.
	resolveFeed.Child(dbClientSpan(b, svcPosts, "SELECT", "posts", n, 5, 40))

	errMul := gc.ErrorMult()
	if ver.Bad {
		if i, on := gc.fault(FaultBadVersion); on {
			errMul += i * 5
		}
	}

	if gc.Chance(0.3) {
		// Good path: dataloader batches all authors into one query.
		root.Attr(attribute.Bool("graphql.dataloader", true))
		authors := dbClientSpan(b, svcUsers, "SELECT", "users", n, 6, 45)
		authors.Attr(attribute.Int("db.batch.size", n))
		resolveFeed.Child(authors)
	} else {
		// N+1: one resolver + one DB round-trip per post, in parallel.
		root.Attr(attribute.Bool("graphql.dataloader", false))
		fan := b.Span(svcGraphQL, "resolve Post.author (N+1)", model.KindInternal, 1, 6).Parallel()
		for i := 0; i < n; i++ {
			r := b.Span(svcGraphQL, "resolve Post.author", model.KindInternal, 1, 5)
			r.Attr(attribute.String(obssemconv.GraphQLFieldName, "author"), attribute.Int("item.index", i))
			db := dbClientSpan(b, svcUsers, "SELECT", "users", 1, 2, 18)
			if gc.Chance(0.003 * errMul) {
				db.Err("query_error", "user lookup failed")
				markSpanError(r, "resolver_error", "author resolver failed")
			}
			r.Child(db)
			fan.Child(r)
		}
		resolveFeed.Child(fan)
	}
	rootInfoLog(gc, root, "graphql query resolved")
	return b.Trace(root)
}
