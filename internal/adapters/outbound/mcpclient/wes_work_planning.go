package mcpclient

import (
	"context"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// WesWorkPlanning implements ports.WesWorkPlanningClient by calling
// wes-work-planning's published get_backlog_telemetry and
// get_rebalance_recommendation MCP tools.
//
// Deliberately the event-raising commands (L3, wes ADR-0037), not their
// side-effect-free peek_* twins: wes-work-planning has no scheduler of its
// own, so this deterministic polling is what raises BacklogThresholdBreached,
// PathThrottled and LaborReassignmentFlagged, which exception-management opens
// exceptions from. It stays until wes-work-planning samples itself. The LLM
// reasoner never calls these: its allow-list names the peek_* queries
// (ADR 0040).
type WesWorkPlanning struct {
	session *Session
}

// NewWesWorkPlanning builds a WesWorkPlanning client for the given
// connection config.
func NewWesWorkPlanning(cfg Config) *WesWorkPlanning {
	return &WesWorkPlanning{session: NewNamedSession("wes-work-planning", cfg)}
}

func (c *WesWorkPlanning) GetBacklogTelemetry(ctx context.Context, pathId string) (ports.BacklogTelemetry, error) {
	var out ports.BacklogTelemetry
	err := c.session.callTool(ctx, "get_backlog_telemetry", map[string]any{argPathID: pathId}, &out)
	return out, err
}

func (c *WesWorkPlanning) GetRebalanceRecommendation(ctx context.Context, pathId string) (ports.RebalanceRecommendation, error) {
	var out ports.RebalanceRecommendation
	err := c.session.callTool(ctx, "get_rebalance_recommendation", map[string]any{argPathID: pathId}, &out)
	return out, err
}
