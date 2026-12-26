package usecases

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/errdesc"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// DailyBriefRunner is the daily brief the sampler builds (*DailyBrief).
type DailyBriefRunner interface {
	Execute(ctx context.Context) policy.DailyBrief
}

// Sample kinds and outcomes for ports.ShadowSampleMetrics.
const (
	sampleFlowBalance = "flow_balance"
	sampleDailyBrief  = "daily_brief"
	outcomeOK         = "ok"
	outcomeError      = "error"
)

// ShadowSampler (ADR 0038, plan decision D7) gives LLM_MODE=shadow data
// without organic traffic: every Interval it asks the flow-balance question
// for each configured path target and builds the daily brief, through the
// very use cases the REST and MCP routes run. Each sample is its own goal
// under the control envelope (ADR 0037), is marked trigger="sampler" and is
// bounded by SampleTimeout. The answers are discarded: only logs and
// counters remain. It is read-only by construction (the use cases it holds
// only read), and no failure, timeout or panic of a sample stops the loop.
type ShadowSampler struct {
	// FlowBalance is the same Execute GET /flow-balance/{pathId} runs
	// (*FlowBalanceAdvisory).
	FlowBalance FlowBalanceDecider
	// DailyBrief is optional: nil skips the brief.
	DailyBrief DailyBriefRunner
	// Targets are the configured path targets (DAILY_BRIEF_PATH_TARGETS);
	// those without a building and shift cannot be asked and are skipped.
	Targets []PathTarget
	// Interval is LLM_SHADOW_SAMPLE_INTERVAL.
	Interval time.Duration
	// SampleTimeout bounds one sample (LLM_TIMEOUT).
	SampleTimeout time.Duration
	// Metrics is optional.
	Metrics ports.ShadowSampleMetrics
	Logger  *slog.Logger
	// NewTicker is a test seam; nil uses time.NewTicker.
	NewTicker func(time.Duration) (<-chan time.Time, func())
}

// Run samples on every tick until ctx is cancelled. The first sample waits
// one full Interval, so a restart loop never turns into a spend loop.
func (s *ShadowSampler) Run(ctx context.Context) {
	ticks, stop := s.ticker()
	defer stop()
	s.logger().InfoContext(ctx, "llm shadow sampler started", "interval", s.Interval.String(), "paths", len(s.sampleable()))
	for {
		select {
		case <-ctx.Done():
			s.logger().InfoContext(ctx, "llm shadow sampler stopped")
			return
		case <-ticks:
			s.Tick(ctx)
		}
	}
}

// Tick takes one round of samples: each sampleable path, then the brief.
func (s *ShadowSampler) Tick(ctx context.Context) {
	for _, t := range s.sampleable() {
		s.sample(ctx, sampleFlowBalance, t.PathId, func(sctx context.Context) error {
			_, err := s.FlowBalance.Execute(sctx, t.BuildingId, t.ShiftId, t.PathId)
			return err
		})
	}
	if s.DailyBrief != nil {
		s.sample(ctx, sampleDailyBrief, "", func(sctx context.Context) error {
			s.DailyBrief.Execute(sctx)
			return nil
		})
	}
}

// sample runs one goal: fresh envelope, sampler trigger, bounded context,
// recovered panic, one log line and one counter.
func (s *ShadowSampler) sample(ctx context.Context, kind, pathId string, run func(context.Context) error) {
	env := controlenvelope.New(controlenvelope.NewGoalID(), time.Now())
	sctx := controlenvelope.WithContext(WithSamplerTrigger(ctx), env)
	sctx, cancel := context.WithTimeout(sctx, s.SampleTimeout)
	defer cancel()

	started := time.Now()
	err := runRecovered(sctx, run)
	outcome := outcomeOK
	attrs := []any{"kind", kind, "goal_id", env.GoalID, "latency_ms", time.Since(started).Milliseconds()}
	if pathId != "" {
		attrs = append(attrs, keyPathID, sanitizeForLog(pathId))
	}
	if err != nil {
		outcome = outcomeError
		attrs = append(attrs, "error", errdesc.Describe(err))
	}
	attrs = append(attrs, "outcome", outcome)
	s.logger().InfoContext(sctx, "llm shadow sample", attrs...)
	if s.Metrics != nil {
		s.Metrics.RecordShadowSample(ctx, kind, outcome)
	}
}

// runRecovered turns a panic inside a sample into an error.
func runRecovered(ctx context.Context, run func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("shadow sample panicked: %v", r)
		}
	}()
	return run(ctx)
}

// sampleable keeps the targets the flow-balance question can be asked
// for (path, building and shift all set), each distinct question once.
func (s *ShadowSampler) sampleable() []PathTarget {
	seen := map[[3]string]bool{}
	out := make([]PathTarget, 0, len(s.Targets))
	for _, t := range s.Targets {
		key := [3]string{t.BuildingId, t.ShiftId, t.PathId}
		if t.PathId == "" || t.BuildingId == "" || t.ShiftId == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, t)
	}
	return out
}

func (s *ShadowSampler) ticker() (<-chan time.Time, func()) {
	if s.NewTicker != nil {
		return s.NewTicker(s.Interval)
	}
	t := time.NewTicker(s.Interval)
	return t.C, t.Stop
}

func (s *ShadowSampler) logger() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}
