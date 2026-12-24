package telemetry_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/telemetry"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

const (
	tokenUsageInstrument = "gen_ai.client.token.usage"
	durationInstrument   = "gen_ai.client.operation.duration"
)

func histogramPoints(t *testing.T, collected metricdata.ResourceMetrics, name string) []metricdata.HistogramDataPoint[float64] {
	t.Helper()
	m, found := metricByName(collected, name)
	if !found {
		t.Fatalf("instrument %q not found", name)
	}
	h, ok := m.Data.(metricdata.Histogram[float64])
	if !ok {
		t.Fatalf("%s is a %T, want a float64 histogram", name, m.Data)
	}
	return h.DataPoints
}

func histAttr(dp metricdata.HistogramDataPoint[float64], key attribute.Key) string {
	v, ok := dp.Attributes.Value(key)
	if !ok {
		return "<absent>"
	}
	return v.AsString()
}

func collectGenAI(t *testing.T, calls ...ports.GenAICall) metricdata.ResourceMetrics {
	t.Helper()
	reader := useManualReader(t)
	m, err := telemetry.NewGenAIMetrics()
	if err != nil {
		t.Fatalf("NewGenAIMetrics: %v", err)
	}
	for _, c := range calls {
		m.RecordGenAICall(context.Background(), c)
	}
	var collected metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &collected); err != nil {
		t.Fatalf("collect: %v", err)
	}
	return collected
}

func TestGenAIMetrics_SuccessRecordsTokensAndDuration(t *testing.T) {
	collected := collectGenAI(t, ports.GenAICall{
		RequestModel: "claude-sonnet-4-5", ResponseModel: "claude-sonnet-4-5-20250929",
		InputTokens: 1200, OutputTokens: 80, Duration: 1500 * time.Millisecond,
	})

	tokens := histogramPoints(t, collected, tokenUsageInstrument)
	if len(tokens) != 2 {
		t.Fatalf("want one input and one output token point, got %d", len(tokens))
	}
	sums := map[string]float64{}
	for _, dp := range tokens {
		assertGenAIBaseAttrs(t, dp)
		if got := histAttr(dp, "error.type"); got != "<absent>" {
			t.Fatalf("token usage must not carry error.type, got %q", got)
		}
		sums[histAttr(dp, "gen_ai.token.type")] = dp.Sum
	}
	if sums["input"] != 1200 || sums["output"] != 80 {
		t.Fatalf("token sums by type = %v", sums)
	}

	dur := histogramPoints(t, collected, durationInstrument)
	if len(dur) != 1 || dur[0].Sum != 1.5 || dur[0].Count != 1 {
		t.Fatalf("duration points = %+v", dur)
	}
	assertGenAIBaseAttrs(t, dur[0])
	if got := histAttr(dur[0], "gen_ai.token.type"); got != "<absent>" {
		t.Fatalf("duration must not carry gen_ai.token.type, got %q", got)
	}
	if got := histAttr(dur[0], "error.type"); got != "<absent>" {
		t.Fatalf("a successful call carries no error.type, got %q", got)
	}
}

func assertGenAIBaseAttrs(t *testing.T, dp metricdata.HistogramDataPoint[float64]) {
	t.Helper()
	want := map[attribute.Key]string{
		"gen_ai.operation.name": "chat",
		"gen_ai.provider.name":  "anthropic",
		"gen_ai.request.model":  "claude-sonnet-4-5",
		"gen_ai.response.model": "claude-sonnet-4-5-20250929",
	}
	for k, v := range want {
		if got := histAttr(dp, k); got != v {
			t.Fatalf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestGenAIMetrics_FailureRecordsDurationWithErrorTypeOnly(t *testing.T) {
	collected := collectGenAI(t, ports.GenAICall{
		RequestModel: "claude-sonnet-4-5", Duration: 250 * time.Millisecond, ErrorType: ports.GenAIErrorHTTP5xx,
	})
	if m, found := metricByName(collected, tokenUsageInstrument); found {
		if h, ok := m.Data.(metricdata.Histogram[float64]); ok && len(h.DataPoints) != 0 {
			t.Fatalf("a failed call has no usage object: want no token points, got %+v", h.DataPoints)
		}
	}
	dur := histogramPoints(t, collected, durationInstrument)
	if len(dur) != 1 {
		t.Fatalf("want one duration point, got %d", len(dur))
	}
	if got := histAttr(dur[0], "error.type"); got != "http_5xx" {
		t.Fatalf("error.type = %q, want http_5xx", got)
	}
	if got := histAttr(dur[0], "gen_ai.response.model"); got != "<absent>" {
		t.Fatalf("no response model on failure: got %q", got)
	}
	if got := histAttr(dur[0], "gen_ai.request.model"); got != "claude-sonnet-4-5" {
		t.Fatalf("gen_ai.request.model = %q", got)
	}
}

func TestGenAIMetrics_UnknownErrorTypeIsBoundedToTransport(t *testing.T) {
	collected := collectGenAI(t, ports.GenAICall{
		RequestModel: "m", Duration: time.Millisecond, ErrorType: ports.GenAIErrorType("rate_limit_error: slow down"),
	})
	dur := histogramPoints(t, collected, durationInstrument)
	if got := histAttr(dur[0], "error.type"); got != "transport" {
		t.Fatalf("an unknown error type must collapse to transport, got %q", got)
	}
}

func TestGenAIMetrics_UsesSemconvUnitsAndBuckets(t *testing.T) {
	collected := collectGenAI(t, ports.GenAICall{RequestModel: "m", ResponseModel: "m", InputTokens: 1, OutputTokens: 1, Duration: time.Second})
	units := map[string]string{tokenUsageInstrument: "{token}", durationInstrument: "s"}
	for name, unit := range units {
		m, _ := metricByName(collected, name)
		if m.Unit != unit {
			t.Fatalf("%s unit = %q, want %q", name, m.Unit, unit)
		}
	}
	tokens := histogramPoints(t, collected, tokenUsageInstrument)
	if b := tokens[0].Bounds; len(b) == 0 || b[0] != 1 || b[len(b)-1] != 67108864 {
		t.Fatalf("token buckets = %v, want the semconv 1..67108864 advisory", b)
	}
	dur := histogramPoints(t, collected, durationInstrument)
	if b := dur[0].Bounds; len(b) == 0 || b[0] != 0.01 || b[len(b)-1] != 81.92 {
		t.Fatalf("duration buckets = %v, want the semconv 0.01..81.92 advisory", b)
	}
}
