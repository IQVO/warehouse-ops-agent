package main

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/config"
)

func samplerConfig(mode string) config.Config {
	cfg := shadowConfig(nil)
	cfg.LLM.Mode = mode
	cfg.LLM.Timeout = 8 * time.Second
	cfg.LLM.ShadowSampleInterval = 15 * time.Minute
	cfg.PathTargets = []config.PathTarget{{SiteCode: "WH1", PathId: "pick-zone-a", BuildingId: "wh1", ShiftId: "shift-1"}}
	return cfg
}

func wiredDecision(t *testing.T, cfg config.Config) decisionSupport {
	t.Helper()
	d := decisionSupport{flowBalance: &usecases.FlowBalanceAdvisory{}, dailyBrief: &usecases.DailyBrief{}}
	if err := wireReasoner(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), d.flowBalance); err != nil {
		t.Fatalf("wireReasoner: %v", err)
	}
	return d
}

// ADR 0038: the sampler exists only in shadow mode.
func TestNewShadowSampler_OnlyInShadowMode(t *testing.T) {
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, mode := range []string{"off", "on"} {
		cfg := samplerConfig(mode)
		if s := newShadowSampler(cfg, quiet, wiredDecision(t, cfg)); s != nil {
			t.Errorf("LLM_MODE=%s: a sampler was built, want none", mode)
		}
	}

	cfg := samplerConfig("shadow")
	s := newShadowSampler(cfg, quiet, wiredDecision(t, cfg))
	if s == nil {
		t.Fatal("LLM_MODE=shadow: no sampler built")
	}
	if s.Interval != 15*time.Minute || s.SampleTimeout != 8*time.Second || len(s.Targets) != 1 || s.Targets[0].PathId != "pick-zone-a" {
		t.Fatalf("sampler = interval %s timeout %s targets %+v", s.Interval, s.SampleTimeout, s.Targets)
	}
	if s.FlowBalance == nil || s.DailyBrief == nil || s.Metrics == nil {
		t.Fatalf("sampler must run the flow-balance and daily-brief use cases and count samples: %+v", s)
	}
}

// Shadow mode whose reasoner was never wired (no use case reasoner) has
// nothing to sample.
func TestNewShadowSampler_NoneWithoutAWiredReasoner(t *testing.T) {
	cfg := samplerConfig("shadow")
	d := decisionSupport{flowBalance: &usecases.FlowBalanceAdvisory{}, dailyBrief: &usecases.DailyBrief{}}
	if s := newShadowSampler(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), d); s != nil {
		t.Fatal("no reasoner wired: want no sampler")
	}
}

// startShadowSampler never blocks the caller (readiness) and its goroutine
// ends when the context is cancelled.
func TestStartShadowSampler_ReturnsAtOnceAndStopsOnCancel(t *testing.T) {
	cfg := samplerConfig("shadow")
	ctx, cancel := context.WithCancel(context.Background())
	start := time.Now()
	done := startShadowSampler(ctx, cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), wiredDecision(t, cfg))
	if time.Since(start) > 2*time.Second { // a blocking start would hang, not take 0.1 s; 100 ms flaked under load
		t.Fatal("starting the sampler must not block")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the sampler did not stop on context cancel")
	}
	if off := startShadowSampler(context.Background(), samplerConfig("off"), slog.New(slog.NewTextHandler(io.Discard, nil)), decisionSupport{}); off != nil {
		t.Fatal("off mode: want no sampler goroutine")
	}
}
