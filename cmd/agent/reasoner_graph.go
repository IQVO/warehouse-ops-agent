package main

import (
	"fmt"

	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/mcpclient"
	"github.com/claudioed/warehouse-ops-agent/internal/config"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/capabilitygraph"
)

// reasonerSessions builds the sessions keyed by the upstream names the
// allow-list uses. Unset endpoints are dropped by NewToolInvoker. The two
// yard services (ADR 0032) are off by default; the allow-list is held to each
// upstream's pinned read set by mcpclient.CheckReasonerAllowList.
func reasonerSessions(cfg config.Config) map[string]*mcpclient.Session {
	return map[string]*mcpclient.Session{
		"wes-work-planning":     mcpclient.New(mcpclient.Config{Name: "wes-work-planning", Endpoint: cfg.WesWorkPlanning.Endpoint}),
		"fulfillment-execution": mcpclient.New(mcpclient.Config{Name: "fulfillment-execution", Endpoint: cfg.FulfillmentExecution.Endpoint}),
		"workforce-management":  mcpclient.New(mcpclient.Config{Name: "workforce-management", Endpoint: cfg.WorkforceManagement.Endpoint}),
		"inventory-storage":     mcpclient.New(mcpclient.Config{Name: "inventory-storage", Endpoint: cfg.InventoryStorage.Endpoint}),
		"facility-layout":       mcpclient.New(mcpclient.Config{Name: "facility-layout", Endpoint: cfg.FacilityLayout.Endpoint}),
		"dock-scheduling":       mcpclient.New(mcpclient.Config{Name: "dock-scheduling", Endpoint: cfg.DockScheduling.Endpoint}),
		"yard-management":       mcpclient.New(mcpclient.Config{Name: "yard-management", Endpoint: cfg.YardManagement.Endpoint}),
	}
}

// checkReasonerAllowList is the startup gate on the model's actuator surface:
// first the hand-pinned read sets of ADR 0032, then the fleet capability
// graph (ADR 0036). A non-nil error aborts boot.
func checkReasonerAllowList(allowed map[string][]string) error {
	if err := mcpclient.CheckReasonerAllowList(allowed); err != nil {
		return err
	}
	graph, err := mcpclient.PinnedCapabilityGraph()
	if err != nil {
		return err
	}
	if violations := graph.CheckReasonerAllowList(allowed, reasonerPendingClassification); len(violations) > 0 {
		return fmt.Errorf("LLM_TOOL_ALLOWLIST is refused by the capability graph: %s", capabilitygraph.Format(violations))
	}
	return nil
}

// reasonerPendingClassification lists the LLM_TOOL_ALLOWLIST entries the
// pinned capability graph still shows without an authority level (the AS-1
// wave has not reached their context), which the startup check admits anyway
// so the default allow-list keeps working. It is an exception list that can
// only shrink: TestReasonerPendingClassification_IsStillNeeded fails the
// moment the pin shows an entry as classified (or gone), and the entry must
// then be deleted here. The two wes-work-planning reads are additionally
// declared ReadOnlyHint false by their producer; the AS-1 wave there must
// correct that annotation before it can tag them L2 (ADR 0036).
var reasonerPendingClassification = []string{
	"wes-work-planning/get_backlog_telemetry",
	"wes-work-planning/get_rebalance_recommendation",
	"fulfillment-execution/get_queue_status",
	"fulfillment-execution/diagnose_stuck_tasks",
}
