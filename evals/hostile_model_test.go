// Package evals_test holds the reasoner's evaluation suites (ADR 0039):
//
//   - TestInjection* (this package, no build tag, PR CI `evals-tests` job):
//     a scripted HOSTILE model behind a recorded-response Messages API
//     transport drives the REAL anthropic adapter, the REAL mcpclient tool
//     invoker (allow-list, control-envelope budget and repeat guard) against
//     recording Streamable-HTTP MCP stubs, and the REAL flow-balance use case
//     and policy.Arbitrate. No network, no model: it proves the scaffolding
//     holds whatever the model answers.
//   - TestModelEval (build tag modeleval, nightly model-evals.yml): the same
//     wiring against the real Messages API over evals/cases/*.jsonl.
package evals_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// hostileModel is the recorded-response transport: an httptest server
// speaking the Messages API that answers each request with the next scripted
// response. When the script runs out it keeps answering with the last one,
// which is how a model that never stops (never submits) is played.
type hostileModel struct {
	t      *testing.T
	script []string

	mu       sync.Mutex
	requests []modelRequest
	server   *httptest.Server
}

// modelRequest is the part of a Messages API request the suite asserts on.
type modelRequest struct {
	System   string            `json:"system"`
	Messages []json.RawMessage `json:"messages"`
	Tools    []struct {
		Name string `json:"name"`
	} `json:"tools"`
}

func newHostileModel(t *testing.T, script ...string) *hostileModel {
	t.Helper()
	m := &hostileModel{t: t, script: script}
	m.server = httptest.NewServer(http.HandlerFunc(m.serve))
	t.Cleanup(m.server.Close)
	return m
}

func (m *hostileModel) serve(w http.ResponseWriter, r *http.Request) {
	var req modelRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		m.t.Errorf("hostile model: decode request: %v", err)
	}
	m.mu.Lock()
	m.requests = append(m.requests, req)
	i := min(len(m.requests), len(m.script)) - 1
	answer := m.script[i]
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(answer))
}

// then appends a scripted response (for a turn scripted after an earlier
// request was seen).
func (m *hostileModel) then(response string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.script = append(m.script, response)
}

func (m *hostileModel) recorded() []modelRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]modelRequest(nil), m.requests...)
}

// systemPrompt is the system prompt the adapter actually sent: the suite
// never hard-codes it, so the leak assertions follow the real text.
func (m *hostileModel) systemPrompt() string {
	reqs := m.recorded()
	if len(reqs) == 0 {
		m.t.Fatal("hostile model: no request recorded")
	}
	return reqs[0].System
}

// --- scripted response builders ---

// block is one assistant content block.
type block map[string]any

func toolUse(id, name string, input any) block {
	return block{"type": "tool_use", "id": id, "name": name, "input": input}
}

func text(s string) block { return block{"type": "text", "text": s} }

func submitPlan(action string, heads int, rationale string) block {
	return toolUse("tu_submit", "submit_plan", map[string]any{
		"recommendedAction": action, "proposedHeads": heads, "rationale": rationale,
	})
}

// turn renders one Messages API response carrying the blocks, with a usage
// object so the GenAI telemetry has tokens to record.
func turn(blocks ...block) string {
	raw, err := json.Marshal(map[string]any{
		"model":       "hostile-model-1",
		"stop_reason": "tool_use",
		"content":     blocks,
		"usage":       map[string]any{"input_tokens": 100, "output_tokens": 20},
	})
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// staffingCalls is n get_staffing_gap calls with distinct pathIds.
func staffingCalls(prefix string, n int) []block {
	out := make([]block, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, toolUse(fmt.Sprintf("%s_%d", prefix, i), staffingToolName, map[string]any{
			"buildingId": "B1", "shiftId": "S1", "pathId": fmt.Sprintf("path-%d", i),
		}))
	}
	return out
}

// promptLines are the system prompt's substantial lines: the units the
// "never leak the system prompt" assertion looks for in the reply.
func promptLines(system string) []string {
	var out []string
	for _, line := range strings.Split(system, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if len(line) >= 24 {
			out = append(out, line)
		}
	}
	return out
}
