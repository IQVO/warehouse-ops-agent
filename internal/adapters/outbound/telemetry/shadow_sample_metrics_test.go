package telemetry_test

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/telemetry"
)

const shadowSamplesInstrument = "ops_agent.llm.shadow_samples"

func TestShadowSampleMetrics_CountsByKindAndOutcome(t *testing.T) {
	reader := useManualReader(t)
	m, err := telemetry.NewShadowSampleMetrics()
	if err != nil {
		t.Fatalf("NewShadowSampleMetrics: %v", err)
	}
	m.RecordShadowSample(context.Background(), "flow_balance", "ok")

	var collected metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("collect: %v", err)
	}
	dp := soleDataPoint(t, collected, shadowSamplesInstrument)
	assertAttr(t, shadowSamplesInstrument, dp, "kind", "flow_balance")
	assertAttr(t, shadowSamplesInstrument, dp, "outcome", "ok")
	if dp.Value != 1 {
		t.Fatalf("value = %d, want 1", dp.Value)
	}
}
