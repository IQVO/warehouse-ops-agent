package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// ShadowSampleMetrics is the OTel implementation of
// ports.ShadowSampleMetrics (ADR 0038):
//
//	ops_agent.llm.shadow_samples{kind,outcome}
//
// kind is flow_balance|daily_brief and outcome ok|error; it exports as
// ops_agent_llm_shadow_samples_total. What a sample learned is on
// ops_agent.llm.arbitrations/agreement{trigger="sampler"}, what it cost on
// the gen_ai.client.* histograms.
type ShadowSampleMetrics struct {
	samples metric.Int64Counter
}

// NewShadowSampleMetrics registers the counter on the global meter.
func NewShadowSampleMetrics() (*ShadowSampleMetrics, error) {
	c, err := otel.Meter("warehouse-ops-agent/llm").Int64Counter("ops_agent.llm.shadow_samples",
		metric.WithDescription("Samples the shadow-mode sampler took, by kind and outcome."),
		metric.WithUnit("{sample}"))
	if err != nil {
		return nil, err
	}
	return &ShadowSampleMetrics{samples: c}, nil
}

// RecordShadowSample implements ports.ShadowSampleMetrics.
func (m *ShadowSampleMetrics) RecordShadowSample(ctx context.Context, kind, outcome string) {
	m.samples.Add(ctx, 1, metric.WithAttributes(
		attribute.String("kind", kind),
		attribute.String("outcome", outcome),
	))
}
