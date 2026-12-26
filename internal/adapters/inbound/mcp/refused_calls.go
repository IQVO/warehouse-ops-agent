package mcp

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

type spannedKey struct{}

// markSpanned records that a tool handler opened its own span.
func markSpanned(ctx context.Context) {
	if spanned, ok := ctx.Value(spannedKey{}).(*bool); ok {
		*spanned = true
	}
}

// spanRefusedCalls gives a tools/call the SDK refused before reaching a
// handler (unknown tool, arguments failing the schema) its own error span.
// The span name is fixed and carries neither the client-chosen tool name nor
// the refusal text (ADR 0042).
func spanRefusedCalls(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/call" {
			return next(ctx, method, req)
		}
		spanned := new(bool)
		start := time.Now()
		res, err := next(context.WithValue(ctx, spannedKey{}, spanned), method, req)
		if !*spanned {
			_, span := otel.Tracer(tracerName).Start(ctx, "mcp.tool refused", trace.WithTimestamp(start))
			span.SetStatus(codes.Error, "refused")
			span.End()
		}
		return res, err
	}
}
