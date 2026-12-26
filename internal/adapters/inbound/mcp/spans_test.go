package mcp_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace/noop"

	inboundmcp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/mcp"
)

// A call the SDK refuses still gets one error span, naming nothing the client chose.
func TestRefusedToolCall_HasAValueFreeErrorSpan(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	srv := httptest.NewServer(inboundmcp.Handler(inboundmcp.NewServer(inboundmcp.Deps{})))
	t.Cleanup(srv.Close)
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()

	_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "secret-tool-name"})

	spans := rec.Ended()
	if len(spans) != 1 || spans[0].Name() != "mcp.tool refused" || spans[0].Status().Code != codes.Error {
		t.Fatalf("spans = %v, want one refused error span", spans)
	}
	if strings.Contains(spans[0].Status().Description, "secret") || len(spans[0].Attributes()) != 0 {
		t.Fatalf("span carries client text: %+v", spans[0])
	}
}
