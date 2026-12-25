package observability_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/claudioed/warehouse-ops-agent/internal/observability"
)

// Setup must succeed with no Collector listening and install W3C propagation.
func TestSetup_UnreachableCollectorIsNotFatal(t *testing.T) {
	t.Cleanup(func() {
		otel.SetTracerProvider(noop.NewTracerProvider())
		otel.SetMeterProvider(metricnoop.NewMeterProvider())
		otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator())
	})
	shutdown, err := observability.Setup(context.Background(), "svc", "1.2.3", "127.0.0.1:1")
	if err != nil || shutdown == nil {
		t.Fatalf("Setup: shutdown nil=%v err=%v", shutdown == nil, err)
	}
	fields := otel.GetTextMapPropagator().Fields()
	if len(fields) < 3 {
		t.Fatalf("propagator fields = %v, want traceparent, tracestate and baggage", fields)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_ = shutdown(ctx)
}
