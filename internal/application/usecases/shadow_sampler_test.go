package usecases_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// sampledCall is what the fake flow balance saw for one sample.
type sampledCall struct {
	building, shift, path string
	goalID                string
	deadline              time.Duration
}

type fakeFlowBalance struct {
	mu    sync.Mutex
	calls []sampledCall
	err   error
	panic bool
	block bool
}

func (f *fakeFlowBalance) Execute(ctx context.Context, b, s, p string) (policy.Decision, error) {
	call := sampledCall{building: b, shift: s, path: p}
	if env, ok := ctx.Value(controlenvelope.ContextKey()).(*controlenvelope.Envelope); ok {
		call.goalID = env.GoalID
	}
	if d, ok := ctx.Deadline(); ok {
		call.deadline = time.Until(d)
	}
	// The trigger is private to usecases; observe it through a real
	// arbitration in TestShadowSampler_RealAdvisoryCountsTriggerSampler.
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
	if f.panic {
		panic("boom")
	}
	if f.block {
		<-ctx.Done()
		return policy.Decision{}, ctx.Err()
	}
	return policy.Decision{RecommendedAction: policy.FlowBalanceActionHold}, f.err
}

func (f *fakeFlowBalance) snapshot() []sampledCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]sampledCall(nil), f.calls...)
}

type fakeBriefRunner struct {
	mu    sync.Mutex
	calls int
	goal  string
}

func (f *fakeBriefRunner) Execute(ctx context.Context) policy.DailyBrief {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if env, ok := ctx.Value(controlenvelope.ContextKey()).(*controlenvelope.Envelope); ok {
		f.goal = env.GoalID
	}
	return policy.DailyBrief{}
}

func (f *fakeBriefRunner) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

type fakeSampleMetrics struct {
	mu       sync.Mutex
	outcomes map[string]int
}

func (m *fakeSampleMetrics) RecordShadowSample(_ context.Context, kind, outcome string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.outcomes == nil {
		m.outcomes = map[string]int{}
	}
	m.outcomes[kind+"/"+outcome]++
}

func (m *fakeSampleMetrics) get(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outcomes[key]
}

func samplerTargets() []usecases.PathTarget {
	return []usecases.PathTarget{
		{SiteCode: "WH1", PathId: "pick", BuildingId: "wh1", ShiftId: "s1"},
		{SiteCode: "WH1", PathId: "pack", BuildingId: "wh1", ShiftId: "s1"},
		{SiteCode: "WH2", PathId: "pick", BuildingId: "wh1", ShiftId: "s1"}, // same advisory question: sampled once
		{SiteCode: "WH3", PathId: "slam"},                                   // no building/shift: not sampleable
	}
}

func newSampler(fb usecases.FlowBalanceDecider, brief usecases.DailyBriefRunner, m ports.ShadowSampleMetrics) *usecases.ShadowSampler {
	return &usecases.ShadowSampler{
		FlowBalance: fb, DailyBrief: brief, Targets: samplerTargets(), Metrics: m,
		Interval: time.Minute, SampleTimeout: time.Second,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestShadowSampler_TickSamplesEachPathOnceAndTheBrief(t *testing.T) {
	fb, brief, m := &fakeFlowBalance{}, &fakeBriefRunner{}, &fakeSampleMetrics{}
	newSampler(fb, brief, m).Tick(context.Background())

	calls := fb.snapshot()
	if len(calls) != 2 || calls[0].path != "pick" || calls[1].path != "pack" || calls[0].building != "wh1" || calls[0].shift != "s1" {
		t.Fatalf("flow balance calls = %+v, want pick then pack, each once", calls)
	}
	if calls[0].goalID == "" || calls[1].goalID == "" || calls[0].goalID == calls[1].goalID {
		t.Fatalf("each sample is its own goal under the control envelope: %q, %q", calls[0].goalID, calls[1].goalID)
	}
	if calls[0].deadline <= 0 || calls[0].deadline > time.Second {
		t.Fatalf("sample deadline = %s, want bounded by SampleTimeout (1s)", calls[0].deadline)
	}
	if brief.count() != 1 || brief.goal == "" {
		t.Fatalf("daily brief runs = %d goal=%q, want one under its own goal", brief.count(), brief.goal)
	}
	if m.get("flow_balance/ok") != 2 || m.get("daily_brief/ok") != 1 {
		t.Fatalf("sample outcomes = %v", m.outcomes)
	}
}

func TestShadowSampler_FailuresNeverCrashTheTick(t *testing.T) {
	for name, fb := range map[string]*fakeFlowBalance{
		"error": {err: errors.New("flow_balance_advisory: unknown action")},
		"panic": {panic: true},
	} {
		t.Run(name, func(t *testing.T) {
			brief, m := &fakeBriefRunner{}, &fakeSampleMetrics{}
			newSampler(fb, brief, m).Tick(context.Background())
			if len(fb.snapshot()) != 2 || brief.count() != 1 {
				t.Fatalf("a failing sample must not stop the others: fb=%d brief=%d", len(fb.snapshot()), brief.count())
			}
			if m.get("flow_balance/error") != 2 {
				t.Fatalf("outcomes = %v, want two flow_balance/error", m.outcomes)
			}
		})
	}
}

func TestShadowSampler_EachSampleIsBoundedBySampleTimeout(t *testing.T) {
	fb, brief := &fakeFlowBalance{block: true}, &fakeBriefRunner{}
	s := newSampler(fb, brief, nil)
	s.SampleTimeout = 50 * time.Millisecond
	start := time.Now()
	s.Tick(context.Background())
	if took := time.Since(start); took > time.Second {
		t.Fatalf("tick took %s; a hung sample must be cut at SampleTimeout", took)
	}
	if len(fb.snapshot()) != 2 || brief.count() != 1 {
		t.Fatal("a timed-out sample must not starve the next one")
	}
}

// fakeTicker hands the test the tick channel and reports Stop.
type fakeTicker struct {
	ch      chan time.Time
	stopped chan struct{}
	every   time.Duration
}

func (f *fakeTicker) factory(d time.Duration) (<-chan time.Time, func()) {
	f.every = d
	return f.ch, func() { close(f.stopped) }
}

func TestShadowSampler_RunSamplesOnEveryTickAndStopsOnCancel(t *testing.T) {
	fb, brief := &fakeFlowBalance{}, &fakeBriefRunner{}
	s := newSampler(fb, brief, nil)
	ticker := &fakeTicker{ch: make(chan time.Time), stopped: make(chan struct{})}
	s.NewTicker = ticker.factory

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	ticker.ch <- time.Now()
	ticker.ch <- time.Now()
	ticker.ch <- time.Now() // the third send only lands once the second tick finished
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return after the context was cancelled")
	}
	select {
	case <-ticker.stopped:
	default:
		t.Fatal("the ticker must be stopped when Run returns")
	}
	if ticker.every != time.Minute {
		t.Fatalf("ticker interval = %s, want the configured Interval", ticker.every)
	}
	if n := brief.count(); n < 2 || n > 3 {
		t.Fatalf("daily brief sampled %d times over 3 ticks, want 2 or 3", n)
	}
}

func TestShadowSampler_RunWithAnAlreadyCancelledContextSamplesNothing(t *testing.T) {
	fb, brief := &fakeFlowBalance{}, &fakeBriefRunner{}
	s := newSampler(fb, brief, nil)
	s.Interval = time.Hour // real ticker: never fires during the test
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	s.Run(ctx)
	if len(fb.snapshot()) != 0 || brief.count() != 0 {
		t.Fatal("no sample is taken at start: the first one waits a full interval")
	}
}

func TestShadowSampler_RealAdvisoryCountsTriggerSampler(t *testing.T) {
	wes, wfm, fe := healthy()
	m := &fakeMetrics{}
	uc := &usecases.FlowBalanceAdvisory{Wes: wes, WFM: wfm, FE: fe, LLMMode: policy.LLMShadow, Metrics: m,
		Reasoner: &fakeReasoner{plan: ports.Plan{RecommendedAction: "assign_labor", ProposedHeads: 4, Rationale: "x"}}}
	s := newSampler(uc, nil, nil)
	s.Targets = []usecases.PathTarget{{PathId: "pick", BuildingId: "b", ShiftId: "s"}}
	s.Tick(context.Background())
	if m.calls != 1 || m.trigger != "sampler" || m.mode != "shadow" || m.agree == nil {
		t.Fatalf("metrics %+v, want one shadow arbitration with trigger=sampler", m)
	}
}
