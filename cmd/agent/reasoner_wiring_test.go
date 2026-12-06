package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
)

// bootLogRecord wires the reasoner and returns the "llm reasoner configured"
// JSON log record.
func bootLogRecord(t *testing.T, model string) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	cfg := shadowConfig(nil)
	cfg.LLM.Model = model
	if err := wireReasoner(context.Background(), cfg, slog.New(slog.NewJSONHandler(&buf, nil)), &usecases.FlowBalanceAdvisory{}); err != nil {
		t.Fatalf("wireReasoner: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == "llm reasoner configured" {
			return rec
		}
	}
	t.Fatalf("no \"llm reasoner configured\" record in %s", buf.String())
	return nil
}

// The boot log names the model the adapter will actually call: the default
// when LLM_MODEL is empty, never "" (ADR 0038).
func TestWireReasoner_LogsTheResolvedModel(t *testing.T) {
	if got := bootLogRecord(t, "")["model"]; got != "claude-sonnet-4-5" {
		t.Fatalf("boot log model = %v, want the resolved default claude-sonnet-4-5", got)
	}
	if got := bootLogRecord(t, "claude-haiku-4-5")["model"]; got != "claude-haiku-4-5" {
		t.Fatalf("boot log model = %v, want the configured claude-haiku-4-5", got)
	}
}
