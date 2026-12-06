package usecases

import "context"

// Trigger values for the arbitration counters (ADR 0038): who asked for a
// model-backed decision.
const (
	// TriggerRequest is an inbound REST or MCP call (the default).
	TriggerRequest = "request"
	// TriggerSampler is the shadow-mode sampler.
	TriggerSampler = "sampler"
)

type triggerKey struct{}

// WithSamplerTrigger marks ctx as a shadow-sampler goal, so the
// arbitration it reaches is counted with trigger="sampler".
func WithSamplerTrigger(ctx context.Context) context.Context {
	return context.WithValue(ctx, triggerKey{}, TriggerSampler)
}

// triggerFrom reads the trigger ctx carries; anything unmarked is a request.
func triggerFrom(ctx context.Context) string {
	if v, ok := ctx.Value(triggerKey{}).(string); ok && v == TriggerSampler {
		return TriggerSampler
	}
	return TriggerRequest
}
