package anthropic

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// apiUsage is the Messages API usage object: token counts only.
type apiUsage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

// Model is the resolved model name (LLM_MODEL or defaultModel), never "".
// The composition root logs it at boot and it is gen_ai.request.model on
// every GenAI metric (ADR 0038).
func (r *Reasoner) Model() string { return r.cfg.Model }

// recordGenAI publishes one Messages API call (retries included) to the
// GenAI metrics, when wired. Only names, counts, a duration and a bounded
// error type leave the adapter: never prompt, tool or reply text.
func (r *Reasoner) recordGenAI(ctx context.Context, started time.Time, resp *apiResponse, err error) {
	if r.cfg.GenAIMetrics == nil {
		return
	}
	call := ports.GenAICall{
		RequestModel: r.cfg.Model,
		Duration:     time.Since(started),
		ErrorType:    genAIErrorType(err),
	}
	if err == nil && resp != nil {
		call.ResponseModel = resp.Model
		call.InputTokens = resp.Usage.InputTokens
		call.OutputTokens = resp.Usage.OutputTokens
	}
	r.cfg.GenAIMetrics.RecordGenAICall(ctx, call)
}

// genAIErrorType maps a call failure onto the closed error.type set
// (timeout, http_4xx, http_5xx, breaker_open, transport).
func genAIErrorType(err error) ports.GenAIErrorType {
	if err == nil {
		return ports.GenAIErrorNone
	}
	if isBreakerRejection(err) {
		return ports.GenAIErrorBreakerOpen
	}
	var status *apiStatusError
	if errors.As(err, &status) {
		if status.Status >= 500 {
			return ports.GenAIErrorHTTP5xx
		}
		return ports.GenAIErrorHTTP4xx
	}
	if isTimeout(err) {
		return ports.GenAIErrorTimeout
	}
	return ports.GenAIErrorTransport
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
