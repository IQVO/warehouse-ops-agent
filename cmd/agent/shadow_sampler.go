package main

import (
	"context"
	"log/slog"

	"github.com/claudioed/warehouse-ops-agent/internal/application/errdesc"

	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/telemetry"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/config"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// newShadowSampler builds the ADR 0038 shadow sampler, or nil when there is
// nothing to sample: LLM_MODE is not shadow, or wireReasoner left the
// flow-balance use case without a reasoner. It samples the configured path
// targets (DAILY_BRIEF_PATH_TARGETS, the same enumeration the daily brief
// uses) and the daily brief, every LLM_SHADOW_SAMPLE_INTERVAL, each sample
// bounded by LLM_TIMEOUT.
func newShadowSampler(cfg config.Config, logger *slog.Logger, decision decisionSupport) *usecases.ShadowSampler {
	mode, err := policy.ParseLLMMode(cfg.LLM.Mode)
	if err != nil || mode != policy.LLMShadow {
		return nil
	}
	if decision.flowBalance == nil || decision.flowBalance.Reasoner == nil {
		return nil
	}
	s := &usecases.ShadowSampler{
		FlowBalance:   decision.flowBalance,
		Targets:       toUseCaseTargets(cfg.PathTargets),
		Interval:      cfg.LLM.ShadowSampleInterval,
		SampleTimeout: cfg.LLM.Timeout,
		Logger:        logger,
	}
	// Assign only a non-nil brief: a nil *DailyBrief in the interface would
	// not read as "no brief".
	if decision.dailyBrief != nil {
		s.DailyBrief = decision.dailyBrief
	}
	var metrics ports.ShadowSampleMetrics
	if m, merr := telemetry.NewShadowSampleMetrics(); merr != nil {
		logger.Warn("llm shadow sampler: sample metrics unavailable", "error", errdesc.Describe(merr))
	} else {
		metrics = m
	}
	s.Metrics = metrics
	return s
}

// startShadowSampler runs the sampler in its own goroutine, so it never
// delays readiness, until ctx is cancelled. It returns a channel closed when
// that goroutine ends, or nil when no sampler runs.
func startShadowSampler(ctx context.Context, cfg config.Config, logger *slog.Logger, decision decisionSupport) <-chan struct{} {
	s := newShadowSampler(cfg, logger, decision)
	if s == nil {
		return nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.Run(ctx)
	}()
	return done
}
