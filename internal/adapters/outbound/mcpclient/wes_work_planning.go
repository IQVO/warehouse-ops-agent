package mcpclient

import (
	"context"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// WesWorkPlanning implements ports.WesWorkPlanningClient by calling
// wes-work-planning's published peek_backlog_telemetry (L1) and
// peek_rebalance_recommendation (L2) MCP tools: the side-effect-free queries
// of wes ADR-0055. Never the get_* twins, which publish
// BacklogThresholdBreached / PathThrottled / LaborReassignmentFlagged on every
// qualifying call (wes ADR-0037) and are L3; this agent reads, it does not
// signal (ADR 0040).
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
	err := c.session.callTool(ctx, "peek_backlog_telemetry", map[string]any{argPathID: pathId}, &out)
	return out, err
}

func (c *WesWorkPlanning) GetRebalanceRecommendation(ctx context.Context, pathId string) (ports.RebalanceRecommendation, error) {
	var out ports.RebalanceRecommendation
	err := c.session.callTool(ctx, "peek_rebalance_recommendation", map[string]any{argPathID: pathId}, &out)
	return out, err
}
