package main

import (
	"fmt"
	"log/slog"

	outbounda2a "github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/a2a"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/config"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// yardDock bundles the three halves of the ADR-0035 yard-and-dock slice. Each
// is nil when what it needs is not configured; every nil leaves the agent
// exactly as it was.
type yardDock struct {
	// brief is the read-side brief (GET /yard-dock-brief, get_yard_dock_brief,
	// authority L1). Built when either dock-scheduling or yard-management has
	// an MCP endpoint; the sections that need the missing one say so.
	brief *usecases.YardDockBrief
	// outlook is the token-less reschedule proposal (propose_reschedule_appointment,
	// authority L2): the ONLY half the MCP server may hold, and the shadow
	// stage of the rollout. Built when dock-scheduling has an MCP endpoint.
	outlook *usecases.RescheduleOutlook
	// act is the human-gated reschedule (REST only, never the MCP server or
	// the reasoner). Built only when DOCK_SCHEDULING_A2A_URL is set.
	act *usecases.AppointmentReschedule
}

// newYardDock wires the ADR-0035 slice:
//
//   - neither MCP endpoint set: all three nil, the slice is off;
//   - an MCP endpoint set: the brief, plus (with dock-scheduling) the
//     token-less outlook; DOCK_SCHEDULING_A2A_URL unset keeps the act off, so
//     both /yard-dock/reschedule routes answer 503 (the shadow stage: the agent
//     says what it would ask dock-scheduling to do, and a person acts
//     elsewhere);
//   - DOCK_SCHEDULING_A2A_URL set: the human-gated act, which needs the dock
//     reads behind its proposals, so setting it without
//     DOCK_SCHEDULING_MCP_ENDPOINT is a startup error.
//
// The act half is handed to the REST adapter ONLY, never to the MCP server or
// the reasoner (internal/architecture/zerowrite asserts that statically).
func newYardDock(cfg config.Config, logger *slog.Logger, dock ports.DockSchedulingClient, yard ports.YardManagementClient) (yardDock, error) {
	if dock == nil && cfg.DockSchedulingA2AURL != "" {
		return yardDock{}, fmt.Errorf("yard dock: DOCK_SCHEDULING_A2A_URL is set but DOCK_SCHEDULING_MCP_ENDPOINT is not: the proposals need the dock reads")
	}
	if dock == nil && yard == nil {
		logger.Info("yard dock disabled (DOCK_SCHEDULING_MCP_ENDPOINT and YARD_MANAGEMENT_MCP_ENDPOINT unset): no brief, no proposals")
		return yardDock{}, nil
	}
	out := yardDock{brief: &usecases.YardDockBrief{Dock: dock, Yard: yard}}
	if dock == nil {
		logger.Info("yard dock reschedule disabled (DOCK_SCHEDULING_MCP_ENDPOINT unset): the brief is yard-only")
		return out, nil
	}
	outlook, err := usecases.NewRescheduleOutlook(out.brief, logger, nil)
	if err != nil {
		return yardDock{}, fmt.Errorf("yard dock: %w", err)
	}
	out.outlook = outlook
	if cfg.DockSchedulingA2AURL == "" {
		logger.Info("yard dock act disabled (DOCK_SCHEDULING_A2A_URL unset): shadow stage, the reschedule proposal is token-less and read-only")
		return out, nil
	}
	signer, err := newSigner(cfg, logger)
	if err != nil {
		return yardDock{}, fmt.Errorf("yard dock: %w", err)
	}
	act, err := usecases.NewAppointmentReschedule(outlook, signer, outbounda2a.NewDockClient(cfg.DockSchedulingA2AURL, nil), logger, nil)
	if err != nil {
		return yardDock{}, fmt.Errorf("yard dock: %w", err)
	}
	out.act = act
	logger.Warn("yard dock act ENABLED: POST /yard-dock/reschedule/proposals[/{proposalId}/approvals] can move one dock appointment through the dock-scheduling agent after explicit confirmation",
		"agent", cfg.DockSchedulingA2AURL, "tokenTTL", cfg.Act.TokenTTL)
	return out, nil
}
