package zerowrite

import (
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/config"
)

// wes-work-planning publishes each of its two reads twice (wes ADR-0055): a
// get_* command that raises BacklogThresholdBreached / PathThrottled /
// LaborReassignmentFlagged (L3, wes ADR-0037) and a side-effect-free peek_*
// query (L1, L2). Neither name carries a write verb, so the prefix scan
// cannot tell them apart; these two tests pin which twin each caller uses
// (ADR 0040).

// wesDeterministicTools is what the deterministic client calls: the
// event-raising commands, on purpose. wes-work-planning has no scheduler of
// its own; this polling is what raises the events exception-management acts
// on, until wes samples itself.
var wesDeterministicTools = []string{"get_backlog_telemetry", "get_rebalance_recommendation"}

// wesReasonerTools is what the LLM reasoner may call by default: only the
// queries. The model must never raise a domain event.
var wesReasonerTools = []string{"peek_backlog_telemetry", "peek_rebalance_recommendation"}

// TestWesWorkPlanningClientCallsTheEventRaisingCommands scans
// wes_work_planning.go and fails unless it names exactly the two get_*
// commands.
func TestWesWorkPlanningClientCallsTheEventRaisingCommands(t *testing.T) {
	path := "../../adapters/outbound/mcpclient/wes_work_planning.go"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	names := calledToolNames(parseGoFile(t, path, src))
	sort.Strings(names)
	if strings.Join(names, ",") != strings.Join(wesDeterministicTools, ",") {
		t.Fatalf("%s calls %v; the deterministic wes-work-planning client calls exactly %v (ADR 0040)", path, names, wesDeterministicTools)
	}
}

// TestReasonerDefaultAllowListReadsWesOnlyThroughPeekQueries fails when
// the default LLM_TOOL_ALLOWLIST names any wes-work-planning tool other than
// the two peek_* queries.
func TestReasonerDefaultAllowListReadsWesOnlyThroughPeekQueries(t *testing.T) {
	t.Setenv("LLM_TOOL_ALLOWLIST", "")
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("loading defaults: %v", err)
	}
	var wes []string
	for _, e := range cfg.LLM.ToolAllowList {
		if tool, ok := strings.CutPrefix(e, "wes-work-planning/"); ok {
			wes = append(wes, tool)
		}
	}
	sort.Strings(wes)
	if strings.Join(wes, ",") != strings.Join(wesReasonerTools, ",") {
		t.Fatalf("default LLM_TOOL_ALLOWLIST names wes-work-planning %v; the reasoner reads wes only through %v (ADR 0040)", wes, wesReasonerTools)
	}
}
