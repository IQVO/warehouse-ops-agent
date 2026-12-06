package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	gobreaker "github.com/sony/gobreaker/v2"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// recordingGenAI captures every RecordGenAICall (ADR 0038).
type recordingGenAI struct {
	mu    sync.Mutex
	calls []ports.GenAICall
}

func (r *recordingGenAI) RecordGenAICall(_ context.Context, call ports.GenAICall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, call)
}

func (r *recordingGenAI) snapshot() []ports.GenAICall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]ports.GenAICall(nil), r.calls...)
}

func newMeteredReasoner(t *testing.T, srv *httptest.Server, rec *recordingGenAI, model string) *Reasoner {
	t.Helper()
	r, err := New(Config{APIKey: "k", BaseURL: srv.URL, Model: model, Timeout: 5 * time.Second, MaxTurns: 3, GenAIMetrics: rec}, &fakeInvoker{})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestModel_ResolvedOnceNeverEmpty(t *testing.T) {
	r, _ := New(Config{APIKey: "k"}, &fakeInvoker{})
	if r.Model() != "claude-sonnet-4-5" {
		t.Fatalf("default model = %q, want claude-sonnet-4-5", r.Model())
	}
	r, _ = New(Config{APIKey: "k", Model: "claude-haiku-4-5"}, &fakeInvoker{})
	if r.Model() != "claude-haiku-4-5" {
		t.Fatalf("configured model = %q", r.Model())
	}
}

func TestReason_RecordsUsagePerCall(t *testing.T) {
	s := &scripted{t: t, responses: []string{
		`{"model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":900,"output_tokens":40},"stop_reason":"end_turn","content":[{"type":"text","text":"hmm"}]}`,
		`{"model":"claude-sonnet-4-5-20250929","usage":{"input_tokens":950,"output_tokens":60},"stop_reason":"tool_use","content":[{"type":"tool_use","id":"tu_2","name":"submit_plan","input":{"recommendedAction":"hold","proposedHeads":0,"rationale":"x"}}]}`,
	}}
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	rec := &recordingGenAI{}
	if _, err := newMeteredReasoner(t, srv, rec, "").Reason(context.Background(), brief()); err != nil {
		t.Fatal(err)
	}
	calls := rec.snapshot()
	if len(calls) != 2 {
		t.Fatalf("want one record per Messages API call, got %d", len(calls))
	}
	want := []struct{ in, out int64 }{{900, 40}, {950, 60}}
	for i, c := range calls {
		if c.RequestModel != "claude-sonnet-4-5" || c.ResponseModel != "claude-sonnet-4-5-20250929" {
			t.Fatalf("call %d models = %q/%q", i, c.RequestModel, c.ResponseModel)
		}
		if c.InputTokens != want[i].in || c.OutputTokens != want[i].out || c.ErrorType != ports.GenAIErrorNone || c.Duration <= 0 {
			t.Fatalf("call %d = %+v", i, c)
		}
	}
}

func TestReason_RecordsFailureWithBoundedErrorType(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   ports.GenAIErrorType
	}{{400, ports.GenAIErrorHTTP4xx}, {529, ports.GenAIErrorHTTP5xx}} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			srv := httptest.NewServer((&scripted{t: t, status: tc.status}).handler())
			defer srv.Close()
			rec := &recordingGenAI{}
			if _, err := newMeteredReasoner(t, srv, rec, "claude-haiku-4-5").Reason(context.Background(), brief()); err == nil {
				t.Fatal("want an error")
			}
			calls := rec.snapshot()
			if len(calls) != 1 || calls[0].ErrorType != tc.want || calls[0].RequestModel != "claude-haiku-4-5" || calls[0].InputTokens != 0 {
				t.Fatalf("records = %+v", calls)
			}
		})
	}
}

func TestReason_NilGenAIMetricsIsANoOp(t *testing.T) {
	s := &scripted{t: t, responses: []string{
		`{"model":"m","usage":{"input_tokens":1,"output_tokens":1},"content":[{"type":"tool_use","id":"t","name":"submit_plan","input":{"recommendedAction":"hold","proposedHeads":0,"rationale":"x"}}]}`,
	}}
	srv := httptest.NewServer(s.handler())
	defer srv.Close()
	if _, err := newReasoner(t, srv, &fakeInvoker{}).Reason(context.Background(), brief()); err != nil {
		t.Fatal(err)
	}
}

func TestGenAIErrorType_IsBounded(t *testing.T) {
	cases := map[string]struct {
		err  error
		want ports.GenAIErrorType
	}{
		"breaker open":      {fmt.Errorf("wrap: %w", gobreaker.ErrOpenState), ports.GenAIErrorBreakerOpen},
		"breaker half-open": {gobreaker.ErrTooManyRequests, ports.GenAIErrorBreakerOpen},
		"deadline":          {&transientError{fmt.Errorf("x: %w", context.DeadlineExceeded)}, ports.GenAIErrorTimeout},
		"4xx":               {&apiStatusError{Status: http.StatusUnauthorized, Err: errors.New("auth")}, ports.GenAIErrorHTTP4xx},
		"5xx":               {&apiStatusError{Status: http.StatusBadGateway, Err: errors.New("gw")}, ports.GenAIErrorHTTP5xx},
		"transport":         {&transientError{errors.New("connection reset")}, ports.GenAIErrorTransport},
		"decode":            {errors.New("anthropic: decode (status 200): bad json"), ports.GenAIErrorTransport},
	}
	for name, tc := range cases {
		if got := genAIErrorType(tc.err); got != tc.want {
			t.Errorf("%s: genAIErrorType = %q, want %q", name, got, tc.want)
		}
	}
	if got := genAIErrorType(nil); got != ports.GenAIErrorNone {
		t.Errorf("nil error = %q, want none", got)
	}
}
