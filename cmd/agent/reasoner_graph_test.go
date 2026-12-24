package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/mcpclient"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/config"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/capabilitygraph"
)

func parsePin(t *testing.T) *capabilitygraph.Graph {
	t.Helper()
	g, err := mcpclient.PinnedCapabilityGraph()
	if err != nil {
		t.Fatalf("pinned capability graph: %v", err)
	}
	return g
}

func shadowConfig(allow []string) config.Config {
	cfg := config.Config{}
	cfg.LLM.Mode = "shadow"
	cfg.LLM.APIKey = "test-key-never-used"
	cfg.LLM.ToolAllowList = allow
	return cfg
}

// The default allow-list must boot the reasoner: every entry is either a
// classified read or a listed, still-needed exception.
func TestReasoner_DefaultAllowListPassesTheCapabilityGraph(t *testing.T) {
	g := parsePin(t)
	if v := g.CheckReasonerAllowList(defaultAllowed(t), reasonerPendingClassification); len(v) != 0 {
		t.Fatalf("default LLM_TOOL_ALLOWLIST refused by the pinned graph: %s", capabilitygraph.Format(v))
	}
	fb := &usecases.FlowBalanceAdvisory{}
	if err := wireReasoner(context.Background(), shadowConfig(nil), slog.New(slog.NewTextHandler(io.Discard, nil)), fb); err != nil {
		t.Fatalf("wireReasoner with the default allow-list: %v", err)
	}
}

func defaultAllowed(t *testing.T) map[string][]string {
	t.Helper()
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("loading defaults: %v", err)
	}
	allowed := map[string][]string{}
	for _, e := range cfg.LLM.ToolAllowList {
		u, tool, _ := strings.Cut(e, "/")
		allowed[u] = append(allowed[u], tool)
	}
	return allowed
}

func TestReasoner_AllowListEntryOutsideTheCapabilityGraphIsAStartupError(t *testing.T) {
	// No route of the pin is unclassified any more (warehouse-docs#216), so
	// the unclassified-without-exception rule is pinned on a synthetic graph
	// in internal/domain/capabilitygraph instead. The two wes-work-planning
	// get_* commands publish domain events (L3): the reasoner reads them only
	// through their peek_* queries (ADR 0040).
	cases := map[string]struct{ entry, reason string }{
		"unknown tool":               {"inventory-storage/no_such_tool", "no route in the capability graph"},
		"write tool":                 {"workforce-management/assign_labor", "requires human confirmation"},
		"event-publishing telemetry": {"wes-work-planning/get_backlog_telemetry", "requires human confirmation (L3)"},
		"event-publishing rebalance": {"wes-work-planning/get_rebalance_recommendation", "requires human confirmation (L3)"},
		"unknown agent":              {"no-such-agent/get_thing", "no route in the capability graph"},
	}
	for name, c := range cases {
		cfg := shadowConfig([]string{"workforce-management/get_staffing_gap", c.entry})
		err := wireReasoner(context.Background(), cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), &usecases.FlowBalanceAdvisory{})
		if err == nil || !strings.Contains(err.Error(), c.entry) || !strings.Contains(err.Error(), c.reason) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// Every upstream with a reasoner session must have MCP routes in the pin: a
// context missing from the catalogue is a catalogue gap, never a blind spot.
func TestReasonerSessions_EveryUpstreamHasRoutesInThePinnedGraph(t *testing.T) {
	g := parsePin(t)
	routes := map[string]int{}
	for _, r := range g.Routes {
		if r.Surface == capabilitygraph.SurfaceMCP {
			routes[r.Context]++
		}
	}
	for upstream := range reasonerSessions(config.Config{}) {
		if routes[upstream] == 0 {
			t.Errorf("upstream %q has a reasoner session but no MCP route in the pinned graph", upstream)
		}
	}
}

// The exception list can only shrink: an entry the pin no longer shows as
// unclassified (tagged by the wave, or gone) must be deleted.
func TestReasonerPendingClassification_IsStillNeeded(t *testing.T) {
	g := parsePin(t)
	if stale := g.StalePending(reasonerPendingClassification); len(stale) != 0 {
		t.Fatalf("delete these entries from reasonerPendingClassification, the pinned graph no longer needs them: %v", stale)
	}
	defaults := defaultAllowed(t)
	for _, p := range reasonerPendingClassification {
		u, tool, _ := strings.Cut(p, "/")
		found := false
		for _, x := range defaults[u] {
			if x == tool {
				found = true
			}
		}
		if !found {
			t.Errorf("exception %q is not on the default allow-list; an exception must name a tool the reasoner is configured to call", p)
		}
	}
}
