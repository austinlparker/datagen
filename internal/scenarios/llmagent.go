package scenarios

import (
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/austin/datagen/internal/model"
	"github.com/austin/datagen/internal/obssemconv"
)

// llmagent models a multi-turn GenAI agent loop following the OTel GenAI
// conventions: invoke_agent -> plan -> chat (tool_use) -> execute_tool
// (embeddings + vector search) -> chat (end_turn). LLM span duration is derived
// from token counts (ttft + output_tokens * time-per-output-token), and the
// llm-rate-limit fault injects retried 429s.
type llmagent struct {
	dims   model.Dimensions
	models model.Weighted[string]
	tools  model.Weighted[string]
}

const svcAgent = "support-agent"

// NewLLMAgent builds the GenAI agent scenario.
func NewLLMAgent() Scenario {
	return &llmagent{
		dims: model.DefaultDimensions(),
		models: model.NewWeighted(
			[]string{"claude-sonnet-4-6", "claude-opus-4-8", "claude-haiku-4-5"},
			[]float64{60, 15, 25},
		),
		tools: model.NewWeighted(
			[]string{"search_kb", "lookup_order", "create_ticket", "check_inventory"},
			[]float64{45, 25, 15, 15},
		),
	}
}

func (a *llmagent) Name() string { return "llmagent" }
func (a *llmagent) Description() string {
	return "GenAI agent loop: invoke_agent -> plan -> chat/tool-calls -> RAG (embeddings + vector search), token-driven latency, 429 retries"
}

type chatTokens struct {
	in, out, cacheRead int
	dur                time.Duration
}

// sampleChat draws token counts and derives the call duration.
func (a *llmagent) sampleChat(gc GenContext, minOut, maxOut int) chatTokens {
	in := 200 + gc.Rand.IntN(3800)
	out := minOut + gc.Rand.IntN(maxOut-minOut+1)
	cacheRead := int(float64(in) * gc.Rand.Float64() * 0.6)
	ttft := time.Duration(150+gc.Rand.IntN(450)) * time.Millisecond
	tpot := time.Duration(6+gc.Rand.IntN(22)) * time.Millisecond
	return chatTokens{in: in, out: out, cacheRead: cacheRead, dur: ttft + time.Duration(out)*tpot}
}

func (a *llmagent) decorate(s *SpanB, conv string, ver model.Version, region string) *SpanB {
	return s.Attr(
		attribute.String(obssemconv.GenAIConversationID, conv),
		attribute.String(obssemconv.ServiceVersion, ver.Tag),
		attribute.String(obssemconv.CloudRegion, region),
	)
}

// chatSpan builds a gen_ai chat span with token usage and derived latency.
func (a *llmagent) chatSpan(b *Builder, gc GenContext, mdl, conv, finish string, tk chatTokens) *SpanB {
	s := b.SpanFixed(svcAgent, "chat "+mdl, model.KindClient, tk.dur)
	return s.Attr(
		attribute.String(obssemconv.GenAIOperationName, "chat"),
		attribute.String(obssemconv.GenAIProviderName, "anthropic"),
		attribute.String(obssemconv.GenAIRequestModel, mdl),
		attribute.String(obssemconv.GenAIResponseModel, mdl),
		attribute.String(obssemconv.GenAIResponseID, fmt.Sprintf("resp_%012x", gc.Rand.Uint64())),
		attribute.String(obssemconv.GenAIResponseFinish, finish),
		attribute.Float64(obssemconv.GenAIRequestTemp, 0.7),
		attribute.Int(obssemconv.GenAIRequestMaxTokens, 4096),
		attribute.Int(obssemconv.GenAIUsageInputTokens, tk.in),
		attribute.Int(obssemconv.GenAIUsageOutputTokens, tk.out),
		attribute.Int(obssemconv.GenAIUsageCacheRead, tk.cacheRead),
		attribute.String(obssemconv.GenAIConversationID, conv),
	)
}

func (a *llmagent) Generate(gc GenContext) *model.Trace {
	b := NewBuilder(gc, a.Name())
	mdl := a.models.Pick(gc.Rand)
	tool := a.tools.Pick(gc.Rand)
	conv := fmt.Sprintf("conv_%010x", gc.Rand.Uint64())
	ver := a.dims.Versions.Pick(gc.Rand)
	region := a.dims.Regions.Pick(gc.Rand)
	user := a.dims.UserID(gc.Rand)

	// bad-version surcharge: the canary version fails more when the fault is on
	// (mirrors ntier's reqCtx.errProb so BubbleUp on service.version works here too).
	badVerAdd := 0.0
	if ver.Bad {
		if intensity, on := gc.fault(FaultBadVersion); on {
			badVerAdd = intensity
		}
	}

	root := b.Span(svcAgent, "invoke_agent support-agent", model.KindClient, 2, 12)
	a.decorate(root, conv, ver, region)
	root.Attr(
		attribute.String(obssemconv.GenAIOperationName, "invoke_agent"),
		attribute.String(obssemconv.GenAIProviderName, "anthropic"),
		attribute.String(obssemconv.GenAIAgentName, "support-agent"),
		attribute.String(obssemconv.GenAIRequestModel, mdl),
		attribute.String(obssemconv.UserID, user),
	)

	plan := b.Span(svcAgent, "plan support-agent", model.KindInternal, 3, 20)
	a.decorate(plan, conv, ver, region)
	plan.Attr(attribute.String(obssemconv.GenAIOperationName, "create_agent"))

	// First turn: model decides to call a tool.
	chat1 := a.chatSpan(b, gc, mdl, conv, "tool_use", a.sampleChat(gc, 30, 200))

	// Rate-limit fault: the first chat 429s, then a retry sibling succeeds.
	if intensity, on := gc.fault(FaultRateLimit); on && gc.Chance(intensity) {
		chat1.Err("rate_limit_exceeded", "429 Too Many Requests")
		chat1.Log(model.SevWarn, "rate limited by provider, backing off", attribute.String(obssemconv.GenAIRequestModel, mdl))
		retry := a.chatSpan(b, gc, mdl, conv, "tool_use", a.sampleChat(gc, 30, 200))
		retry.Attr(attribute.Bool("gen_ai.request.is_retry", true))
		root.Child(plan, chat1, retry)
	} else {
		root.Child(plan, chat1)
	}

	// Tool execution with a RAG branch (embeddings + vector search).
	exec := b.Span(svcAgent, "execute_tool "+tool, model.KindInternal, 4, 30)
	a.decorate(exec, conv, ver, region)
	exec.Attr(
		attribute.String(obssemconv.GenAIOperationName, "execute_tool"),
		attribute.String(obssemconv.GenAIToolName, tool),
		attribute.String(obssemconv.GenAIToolType, "function"),
		attribute.String(obssemconv.GenAIToolCallID, fmt.Sprintf("call_%010x", gc.Rand.Uint64())),
	)

	if tool == "search_kb" {
		embTok := a.sampleChat(gc, 1, 2)
		emb := b.SpanFixed(svcAgent, "embeddings text-embedding-3-small", model.KindClient, time.Duration(40+gc.Rand.IntN(120))*time.Millisecond)
		emb.Attr(
			attribute.String(obssemconv.GenAIOperationName, "embeddings"),
			attribute.String(obssemconv.GenAIProviderName, "openai"),
			attribute.String(obssemconv.GenAIRequestModel, "text-embedding-3-small"),
			attribute.Int(obssemconv.GenAIUsageInputTokens, embTok.in),
		)
		search := b.Span(svcAgent, "SEARCH knowledge_base", model.KindClient, 8, 60)
		search.Attr(
			attribute.String(obssemconv.DBSystemName, "qdrant"),
			attribute.String(obssemconv.DBOperationName, "SEARCH"),
			attribute.String(obssemconv.DBCollectionName, "knowledge_base"),
			attribute.Int("gen_ai.retrieval.top_k", 5),
			attribute.Int(obssemconv.DBResponseRows, 3+gc.Rand.IntN(5)),
		)
		exec.Child(emb, search)
	}

	// Occasional tool failure (independent of rate limiting).
	toolFailed := false
	if gc.Chance(0.02*gc.ErrorMult() + badVerAdd) {
		exec.Err("tool_execution_error", tool+" returned an error")
		exec.Log(model.SevError, "tool execution failed", attribute.String(obssemconv.GenAIToolName, tool))
		toolFailed = true
	}
	root.Child(exec)

	// Second turn: synthesize the final answer.
	finish := "end_turn"
	chat2 := a.chatSpan(b, gc, mdl, conv, finish, a.sampleChat(gc, 80, 800))
	root.Child(chat2)

	// Rare hard failure: model overloaded, whole invocation fails.
	if gc.Chance(0.006*gc.ErrorMult() + badVerAdd) {
		chat2.Err("model_overloaded", "529 Overloaded")
		root.Err("agent_error", "agent failed to complete request")
		root.Log(model.SevError, "agent invocation failed", attribute.String(obssemconv.GenAIConversationID, conv))
	} else if toolFailed {
		// agent recovered from a tool failure
		root.Log(model.SevWarn, "agent completed with degraded tool results", attribute.String(obssemconv.GenAIConversationID, conv))
	} else if gc.Chance(0.7) {
		root.Log(model.SevInfo, "agent completed request", attribute.String(obssemconv.GenAIConversationID, conv))
	}

	return b.Trace(root)
}
