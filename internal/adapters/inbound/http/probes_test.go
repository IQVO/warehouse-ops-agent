package http_test

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	inboundhttp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/http"
)

func TestProbes_LeaveNoSpanAndNoRequestLog(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	var logs bytes.Buffer
	router := inboundhttp.NewRouter(&inboundhttp.Handlers{Logger: slog.New(slog.NewJSONHandler(&logs, nil))}, "test")
	for _, path := range []string{"/healthz", "/readyz"} {
		router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	if len(rec.Ended()) != 0 || logs.Len() != 0 {
		t.Fatalf("spans=%d logs=%q, want none for probes", len(rec.Ended()), logs.String())
	}
}
