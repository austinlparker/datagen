package scenarios

import (
	"fmt"
	"math/rand/v2"

	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// cipipe models a CI/CD pipeline run: checkout -> build (with sub-steps) ->
// test (parallel shards each running many test cases) -> deploy. Flaky test
// cases fail within shards; any failure fails the test stage and skips deploy.
// The total test count (and span count) scales with the "width" knob param. The
// root is a long-lived span (tens of seconds), giving a very different temporal
// shape from the request scenarios.
type cipipe struct {
	dims model.Dimensions
}

const svcCI = "ci-runner"

// NewCIPipeline builds the CI/CD scenario.
func NewCIPipeline() Scenario { return &cipipe{dims: model.DefaultDimensions()} }

func (c *cipipe) Name() string { return "ci-pipeline" }
func (c *cipipe) Description() string {
	return "CI/CD run: checkout -> build (compile/link/package) -> test (parallel shards x cases) -> deploy. Flaky tests fail shards and gate deploy. Param 'width' = total test cases (default ~80-500)."
}

func (c *cipipe) Generate(gc GenContext) *model.Trace {
	b := NewBuilder(gc, c.Name())
	branch := pickBranch(gc.Rand)
	ver := c.dims.Versions.Pick(gc.Rand)
	runID := fmt.Sprintf("run_%08d", gc.Rand.IntN(100000000))
	commit := fmt.Sprintf("%08x", gc.Rand.Uint32())

	tests := gc.Width(80, 420, 4, 5000) // total test cases
	shards := tests / 50
	if shards < 1 {
		shards = 1
	}
	if shards > 32 {
		shards = 32
	}

	root := b.Span(svcCI, "pipeline "+branch, model.KindInternal, 2, 10)
	root.Attr(
		attribute.String(obssemconv.CICDPipelineName, "build-test-deploy"),
		attribute.String(obssemconv.CICDPipelineRunID, runID),
		attribute.String(obssemconv.VCSRefHeadName, branch),
		attribute.String(obssemconv.VCSChangeID, commit),
		attribute.String(obssemconv.ServiceVersion, ver.Tag),
		attribute.Int("cicd.test.count", tests),
	)

	root.Child(c.stage(b, "checkout", runID, 800, 3000))

	build := c.stage(b, "build", runID, 6000, 30000)
	build.Child(
		c.step(b, "compile", 4000, 20000),
		c.step(b, "link", 800, 4000),
		c.step(b, "package", 1000, 6000),
	)
	root.Child(build)

	// Test stage: parallel shards, each running a slice of the test cases.
	testStage := b.Span(svcCI, "task test", model.KindInternal, 200, 1500).Parallel()
	testStage.Attr(attribute.String(obssemconv.CICDTaskName, "test"))
	flakyP := 0.001 * gc.ErrorMult()
	if ver.Bad {
		if i, on := gc.fault(FaultBadVersion); on {
			flakyP += i * 0.01
		}
	}
	failed := 0
	per := tests / shards
	remaining := tests
	for si := 0; si < shards; si++ {
		nn := per
		if si == shards-1 {
			nn = remaining
		}
		remaining -= nn
		shard := b.Span(svcCI, fmt.Sprintf("test-shard-%d", si), model.KindInternal, 50, 400)
		shard.Attr(
			attribute.String(obssemconv.CICDWorkerName, fmt.Sprintf("runner-%d", si)),
			attribute.Int("cicd.test.shard_size", nn),
		)
		shardFailed := false
		for ti := 0; ti < nn; ti++ {
			tc := b.Span(svcCI, "test case", model.KindInternal, 1, 12)
			tc.Attr(attribute.Int("test.index", ti))
			if gc.Chance(flakyP) {
				tc.Err("test_failed", "assertion failed")
				failed++
				shardFailed = true
			}
			shard.Child(tc)
		}
		if shardFailed {
			shard.Err("shard_failed", "one or more tests failed")
		}
		testStage.Child(shard)
	}
	root.Child(testStage)

	if failed > 0 {
		testStage.Err("tests_failed", fmt.Sprintf("%d test(s) failed", failed))
		root.SetAttr(attribute.String(obssemconv.CICDPipelineRunState, "failure"))
		root.Err("pipeline_failed", "tests failed; deploy skipped")
		root.Log(model.SevError, "pipeline failed", attribute.Int("cicd.tests_failed", failed))
	} else {
		root.Child(c.stage(b, "deploy", runID, 3000, 12000))
		root.SetAttr(attribute.String(obssemconv.CICDPipelineRunState, "success"))
		root.Log(model.SevInfo, "pipeline succeeded", attribute.String(obssemconv.CICDPipelineRunID, runID))
	}
	return b.Trace(root)
}

func (c *cipipe) stage(b *Builder, name, runID string, p50, p99 int) *SpanB {
	return b.Span(svcCI, "task "+name, model.KindInternal, p50, p99).Attr(
		attribute.String(obssemconv.CICDTaskName, name),
		attribute.String(obssemconv.CICDPipelineRunID, runID),
	)
}

func (c *cipipe) step(b *Builder, name string, p50, p99 int) *SpanB {
	return b.Span(svcCI, name, model.KindInternal, p50, p99)
}

func pickBranch(r *rand.Rand) string {
	branches := []string{"main", "develop", "feature/checkout-v2", "release/1.4", "hotfix/auth"}
	return branches[r.IntN(len(branches))]
}
