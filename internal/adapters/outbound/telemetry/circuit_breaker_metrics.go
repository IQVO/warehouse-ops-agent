package telemetry

import (
	"context"
	"sync"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// circuitBreakerGaugeName follows this fleet's OTel-metric-name-becomes-
// Prometheus-metric-name convention (ADR-0010's standard metrics
// convention, and mirroring order-management's ADR-0025 gauge of the
// same name): the OTel Collector's prometheus exporter turns the
// dot-separated instrument name into the underscore-separated series
// `circuit_breaker_state` the plan (section 2.6) and the new ADR ask
// for, labelled dependency="anthropic-llm" (today the only breaker this
// service has).
const circuitBreakerGaugeName = "circuit_breaker.state"

// dependencyKey is the one attribute this gauge carries: which
// downstream dependency's breaker changed state.
var dependencyKey = attribute.Key("dependency")

// CircuitBreakerMetrics implements resilience.StateRecorder against the
// SAME global MeterProvider ArbitrationMetrics already uses (installed
// by observability.Setup) — this service has exactly one Prometheus-
// facing registry (the OTel Collector's own re-exporter), and this
// instrument reuses it rather than standing up a second, parallel
// prometheus.Registry.
type CircuitBreakerMetrics struct {
	gauge metric.Int64Gauge
}

// NewCircuitBreakerMetrics registers the circuit_breaker.state gauge.
// Mirrors NewArbitrationMetrics' error contract: this only fails on an
// invalid instrument name (a programming error), so a caller that would
// rather run without the metric than not at all can pass a nil
// resilience.StateRecorder instead of propagating this error fatally.
var (
	sharedOnce sync.Once
	shared     *CircuitBreakerMetrics
	errShared  error
)

// SharedCircuitBreakerMetrics is the process-wide recorder. otel.Meter refuses a
// second instrument of the same name, so the LLM breaker's recorder (the reasoner
// wiring) and the peer breakers' recorder (the act-slice composition root) must be
// one object; the first caller creates it, the others get it.
func SharedCircuitBreakerMetrics() (*CircuitBreakerMetrics, error) {
	sharedOnce.Do(func() { shared, errShared = NewCircuitBreakerMetrics() })
	return shared, errShared
}

func NewCircuitBreakerMetrics() (*CircuitBreakerMetrics, error) {
	gauge, err := otel.Meter("warehouse-ops-agent/resilience").Int64Gauge(
		circuitBreakerGaugeName,
		metric.WithDescription("Circuit breaker state per downstream dependency (0=closed, 1=half-open, 2=open)."),
		metric.WithUnit("{state}"),
	)
	if err != nil {
		return nil, err
	}
	return &CircuitBreakerMetrics{gauge: gauge}, nil
}

// SetState implements resilience.StateRecorder. state is
// gobreaker.State's own int value (0/1/2), recorded verbatim — see
// resilience.RecordStateChange's doc comment for why no translation is
// needed here.
func (m *CircuitBreakerMetrics) SetState(dependency string, state int64) {
	m.gauge.Record(context.Background(), state, metric.WithAttributes(dependencyKey.String(dependency)))
}
