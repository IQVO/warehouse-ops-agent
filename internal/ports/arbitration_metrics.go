package ports

import "context"

// ArbitrationMetrics records, per use case, how the deterministic policy
// and the model-backed Reasoner were combined (ADR 0004). The shadow-mode
// rollout gate is the agreement ratio this feeds.
//
// trigger says who asked: "request" (an inbound REST/MCP call) or
// "sampler" (the shadow-mode sampler, ADR 0038), so organic and sampled
// agreement can be read apart.
//
// agree is nil when no valid plan was available (off mode, transport
// error, invalid plan) -- callers must not coerce it to false.
type ArbitrationMetrics interface {
	RecordArbitration(ctx context.Context, useCase, mode, source, trigger string, agree *bool)
}

// ShadowSampleMetrics counts the shadow sampler's samples (ADR 0038):
// kind is flow_balance or daily_brief, outcome is ok or error. The
// decisions themselves are discarded; the arbitration and GenAI metrics
// already carry what a sample learned and cost.
type ShadowSampleMetrics interface {
	RecordShadowSample(ctx context.Context, kind, outcome string)
}
