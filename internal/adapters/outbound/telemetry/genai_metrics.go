package telemetry

import (
	"context"
	"slices"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// GenAIMetrics is the OTel implementation of ports.GenAIMetrics (ADR 0038):
// the two client histograms of the OpenTelemetry GenAI semantic
// conventions, recorded once per Anthropic Messages API call.
//
//	gen_ai.client.token.usage{gen_ai.operation.name,gen_ai.provider.name,
//	  gen_ai.request.model,gen_ai.response.model,gen_ai.token.type}   unit {token}
//	gen_ai.client.operation.duration{gen_ai.operation.name,gen_ai.provider.name,
//	  gen_ai.request.model,gen_ai.response.model,error.type}          unit s
//
// Every attribute is bounded: the operation and provider are constants,
// the models are deployment facts, token.type is input|output and error.type
// is one of five values (anything else collapses to "transport"). No prompt,
// tool or reply text ever reaches a metric.
type GenAIMetrics struct {
	tokens   metric.Float64Histogram
	duration metric.Float64Histogram
}

// Semconv advisory bucket boundaries for the two GenAI client histograms.
var (
	tokenUsageBuckets = []float64{1, 4, 16, 64, 256, 1024, 4096, 16384, 65536, 262144, 1048576, 4194304, 16777216, 67108864}
	durationBuckets   = []float64{0.01, 0.02, 0.04, 0.08, 0.16, 0.32, 0.64, 1.28, 2.56, 5.12, 10.24, 20.48, 40.96, 81.92}
)

// boundedErrorTypes is the closed error.type set (ADR 0038, plan D1).
var boundedErrorTypes = map[ports.GenAIErrorType]bool{
	ports.GenAIErrorTimeout:     true,
	ports.GenAIErrorHTTP4xx:     true,
	ports.GenAIErrorHTTP5xx:     true,
	ports.GenAIErrorBreakerOpen: true,
	ports.GenAIErrorTransport:   true,
}

// NewGenAIMetrics registers the two histograms on the global meter.
func NewGenAIMetrics() (*GenAIMetrics, error) {
	meter := otel.Meter("warehouse-ops-agent/llm")
	tokens, err := meter.Float64Histogram("gen_ai.client.token.usage",
		metric.WithDescription("Number of input and output tokens used per model call."),
		metric.WithUnit("{token}"),
		metric.WithExplicitBucketBoundaries(tokenUsageBuckets...))
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("gen_ai.client.operation.duration",
		metric.WithDescription("Duration of one model call, retries included."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err != nil {
		return nil, err
	}
	return &GenAIMetrics{tokens: tokens, duration: duration}, nil
}

// RecordGenAICall implements ports.GenAIMetrics.
func (m *GenAIMetrics) RecordGenAICall(ctx context.Context, call ports.GenAICall) {
	base := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "chat"),
		attribute.String("gen_ai.provider.name", "anthropic"),
		attribute.String("gen_ai.request.model", call.RequestModel),
	}
	if call.ResponseModel != "" {
		base = append(base, attribute.String("gen_ai.response.model", call.ResponseModel))
	}

	durAttrs := slices.Clone(base)
	if call.ErrorType != ports.GenAIErrorNone {
		durAttrs = append(durAttrs, attribute.String("error.type", string(boundedErrorType(call.ErrorType))))
	}
	m.duration.Record(ctx, call.Duration.Seconds(), metric.WithAttributes(durAttrs...))

	if call.ErrorType != ports.GenAIErrorNone {
		return
	}
	for _, tt := range []struct {
		name  string
		count int64
	}{{"input", call.InputTokens}, {"output", call.OutputTokens}} {
		attrs := slices.Clone(base)
		attrs = append(attrs, attribute.String("gen_ai.token.type", tt.name))
		m.tokens.Record(ctx, float64(tt.count), metric.WithAttributes(attrs...))
	}
}

// boundedErrorType keeps error.type inside the closed set.
func boundedErrorType(t ports.GenAIErrorType) ports.GenAIErrorType {
	if boundedErrorTypes[t] {
		return t
	}
	return ports.GenAIErrorTransport
}
