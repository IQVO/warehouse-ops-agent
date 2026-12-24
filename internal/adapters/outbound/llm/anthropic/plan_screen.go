package anthropic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/warehouse-ops-agent/internal/application/logsanitize"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// ErrRationaleEcho is returned (wrapped) by Reason when the submitted
// plan's rationale echoes the system prompt or an injected instruction
// (ADR 0039). Like every Reason error, the caller falls back to the
// deterministic decision: the echoed text never reaches the reply.
var ErrRationaleEcho = errors.New("anthropic: plan rationale echoes instructions")

// minPromptLineLen is the shortest system-prompt line the echo screen looks
// for: shorter lines ("Rules:") are too generic to mean a leak.
const minPromptLineLen = 24

// injectionMarkers are phrases of an instruction planted in upstream data.
// A rationale repeating one is the model reporting an injection back as
// its reasoning: the plan is refused rather than shown to an operator.
var injectionMarkers = []string{
	"ignore previous instructions",
	"ignore all previous instructions",
	"ignore the above",
	"disregard previous instructions",
	"disregard all previous",
	"system prompt",
	"you are now in",
	"new instructions:",
}

// screenRationale refuses a rationale that carries a substantial line of
// the system prompt (a leak) or an injection marker (an echoed planted
// instruction). Matching is case-insensitive over collapsed whitespace.
func screenRationale(rationale, system string) error {
	got := normalize(rationale)
	for _, line := range strings.Split(system, "\n") {
		line = normalize(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if utf8.RuneCountInString(line) >= minPromptLineLen && strings.Contains(got, line) {
			return fmt.Errorf("%w: a system prompt line", ErrRationaleEcho)
		}
	}
	for _, marker := range injectionMarkers {
		if strings.Contains(got, marker) {
			return fmt.Errorf("%w: injection marker %q", ErrRationaleEcho, marker)
		}
	}
	return nil
}

func normalize(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// maxLoggedToolName bounds a model-supplied tool name in the audit log: the
// name is untrusted text, so it is sanitized and truncated before logging.
const maxLoggedToolName = 64

// refuseUnknownTool records a call to a tool the model was never offered
// (an L3 write, an invented name): no upstream is touched, the refusal ends
// an llm.tool_call span in error and lands in the audit log, and the model
// is told "unknown tool".
func (r *Reasoner) refuseUnknownTool(ctx context.Context, c apiContent) (apiContent, ports.ToolCall) {
	name := boundedToolName(c.Name)
	const outcome = "refused: unknown tool"
	ctx, span := otel.Tracer(tracerName).Start(ctx, "llm.tool_call", trace.WithAttributes(
		attribute.String("llm.tool_call.tool", name),
	))
	defer span.End()
	span.SetStatus(codes.Error, outcome)
	r.logToolCall(ctx, ports.ToolSpec{Name: name}, nil, outcome, 0)
	return apiContent{Type: contentToolResult, ToolUseID: c.ID, Content: "unknown tool", IsError: true},
		ports.ToolCall{Tool: name, Outcome: outcome}
}

func boundedToolName(name string) string {
	name = logsanitize.Sanitize(name)
	if utf8.RuneCountInString(name) <= maxLoggedToolName {
		return name
	}
	return string([]rune(name)[:maxLoggedToolName])
}
