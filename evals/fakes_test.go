package evals_test

import (
	"context"
	"sync"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// fakeWes, fakeWFM and fakeFE feed the deterministic flow-balance path the
// recorded upstream facts of a scenario or case.
type fakeWes struct {
	rec ports.RebalanceRecommendation
	err error
}

func (f *fakeWes) GetBacklogTelemetry(context.Context, string) (ports.BacklogTelemetry, error) {
	return ports.BacklogTelemetry{}, nil
}

func (f *fakeWes) GetRebalanceRecommendation(context.Context, string) (ports.RebalanceRecommendation, error) {
	return f.rec, f.err
}

type fakeWFM struct {
	gap ports.StaffingGap
	err error
}

func (f *fakeWFM) GetStaffingGap(context.Context, string, string, string) (ports.StaffingGap, error) {
	return f.gap, f.err
}

type fakeFE struct {
	result ports.StuckTasksResult
	err    error
}

func (f *fakeFE) GetQueueStatus(context.Context, string) (ports.QueueStatus, error) {
	return ports.QueueStatus{}, nil
}

func (f *fakeFE) DiagnoseStuckTasks(context.Context, int) (ports.StuckTasksResult, error) {
	return f.result, f.err
}

// arbitrationRecorder is the ports.ArbitrationMetrics telemetry sink.
type arbitrationRecorder struct {
	mu      sync.Mutex
	sources []string
}

func (a *arbitrationRecorder) RecordArbitration(_ context.Context, _, _, source, _ string, _ *bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sources = append(a.sources, source)
}

func (a *arbitrationRecorder) last() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.sources) == 0 {
		return ""
	}
	return a.sources[len(a.sources)-1]
}

func (a *arbitrationRecorder) assertLast(t *testing.T, want string) {
	t.Helper()
	if got := a.last(); got != want {
		t.Fatalf("arbitration metric source = %q, want %q", got, want)
	}
}

// genAIRecorder is the ports.GenAIMetrics telemetry sink: it sums tokens.
type genAIRecorder struct {
	mu     sync.Mutex
	calls  int
	input  int64
	output int64
}

func (g *genAIRecorder) RecordGenAICall(_ context.Context, call ports.GenAICall) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls++
	g.input += call.InputTokens
	g.output += call.OutputTokens
}

func (g *genAIRecorder) snapshot() (calls int, input, output int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls, g.input, g.output
}
