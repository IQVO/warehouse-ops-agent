package ports

import (
	"context"
	"time"
)

// GenAIErrorType is the bounded error.type value a failed model call is
// recorded with (ADR 0038). Nothing outside this set is ever emitted, so the
// label stays low-cardinality whatever the provider answers.
type GenAIErrorType string

const (
	// GenAIErrorNone marks a successful call: no error.type attribute.
	GenAIErrorNone GenAIErrorType = ""
	// GenAIErrorTimeout is a deadline exceeded before the provider answered.
	GenAIErrorTimeout GenAIErrorType = "timeout"
	// GenAIErrorHTTP4xx is a provider answer with a 4xx status.
	GenAIErrorHTTP4xx GenAIErrorType = "http_4xx"
	// GenAIErrorHTTP5xx is a provider answer with a 5xx status.
	GenAIErrorHTTP5xx GenAIErrorType = "http_5xx"
	// GenAIErrorBreakerOpen is the circuit breaker refusing the call (ADR 0011).
	GenAIErrorBreakerOpen GenAIErrorType = "breaker_open"
	// GenAIErrorTransport is every other failure (dial, reset, decode).
	GenAIErrorTransport GenAIErrorType = "transport"
)

// GenAICall is one model operation (one Messages API call, retries
// included) as the OTel GenAI semantic conventions see it. It carries
// names and counts only: never prompt, tool or reply text.
type GenAICall struct {
	// RequestModel is the model the adapter asked for (configured or default).
	RequestModel string
	// ResponseModel is the model the provider says answered; empty on failure.
	ResponseModel string
	// InputTokens and OutputTokens come from the provider's usage object;
	// both zero when the call failed.
	InputTokens  int64
	OutputTokens int64
	// Duration is the wall time of the call, retries included.
	Duration time.Duration
	// ErrorType is GenAIErrorNone on success.
	ErrorType GenAIErrorType
}

// GenAIMetrics records model calls as gen_ai.client.token.usage and
// gen_ai.client.operation.duration (ADR 0038).
type GenAIMetrics interface {
	RecordGenAICall(ctx context.Context, call GenAICall)
}
