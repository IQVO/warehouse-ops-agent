package mcp_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	inboundmcp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/mcp"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

var ydNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ydAt(h, m int) time.Time { return time.Date(2026, 12, 2, h, m, 0, 0, time.UTC) }

// fakeYardDock answers the dock reads the yard-dock tools make.
type fakeYardDock struct {
	ports.DockSchedulingClient
	items []ports.DockAppointment
	free  []ports.DockSpan
}

func (f *fakeYardDock) ListAtRiskAppointments(context.Context, string, int, string) (ports.DockAppointmentPage, error) {
	return ports.DockAppointmentPage{Items: f.items}, nil
}

func (f *fakeYardDock) GetDockCalendar(context.Context, string) (ports.DockCalendar, error) {
	return ports.DockCalendar{Settings: ports.DockCalendarSettings{SlotGranularityMinutes: 30}}, nil
}

func (f *fakeYardDock) GetDoorAvailability(context.Context, string, time.Time, time.Time, int) (ports.DockDoorAvailability, error) {
	return ports.DockDoorAvailability{FreeWindows: f.free}, nil
}

func atRiskCause(s string) *string { return &s }

func yardDockServer(t *testing.T) string {
	t.Helper()
	eta := ydAt(15, 10)
	dock := &fakeYardDock{
		items: []ports.DockAppointment{{
			AppointmentID: "appt-1", SiteID: "WH1", DoorCode: "D1", State: "BOOKED", AtRisk: true, AtRiskCause: atRiskCause("LATE_ETA"), Version: 4,
			WindowStart: ydAt(13, 0), WindowEnd: ydAt(14, 0), ETA: &ports.DockETA{ETAAt: eta},
		}},
		free: []ports.DockSpan{{Start: ydAt(13, 0), End: ydAt(20, 0)}},
	}
	brief := &usecases.YardDockBrief{Dock: dock, Now: func() time.Time { return ydNow }}
	outlook, err := usecases.NewRescheduleOutlook(brief, nil, func() time.Time { return ydNow })
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(inboundmcp.Handler(inboundmcp.NewServer(inboundmcp.Deps{
		DailyBrief: &usecases.DailyBrief{}, YardDockBrief: brief, RescheduleOutlook: outlook,
	})))
	t.Cleanup(srv.Close)
	return srv.URL
}

func callYard(t *testing.T, url, tool, args string) (*sdk.CallToolResult, map[string]any) {
	t.Helper()
	var a map[string]any
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		t.Fatal(err)
	}
	res, err := connect(t, url).CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: a})
	if err != nil {
		t.Fatalf("call %s: %v", tool, err)
	}
	var out map[string]any
	if !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(raw, &out)
	}
	return res, out
}

func TestYardDockTools_OnlyAdvertisedWhenWired(t *testing.T) {
	for _, tool := range listAllTools(t, inboundmcp.Deps{DailyBrief: &usecases.DailyBrief{}}) {
		if tool.Name == "get_yard_dock_brief" || tool.Name == "propose_reschedule_appointment" {
			t.Errorf("%s advertised with nothing wired", tool.Name)
		}
	}
	seen := map[string]bool{}
	for _, tool := range listAllTools(t, inboundmcp.Deps{DailyBrief: &usecases.DailyBrief{}, YardDockBrief: &usecases.YardDockBrief{Dock: &fakeYardDock{}}}) {
		seen[tool.Name] = true
	}
	if !seen["get_yard_dock_brief"] || seen["propose_reschedule_appointment"] {
		t.Errorf("brief only wired: tools = %v", seen)
	}
}

func TestGetYardDockBrief_ReturnsTheRankedSectionsWithSources(t *testing.T) {
	res, out := callYard(t, yardDockServer(t), "get_yard_dock_brief", `{"siteId":"WH1"}`)
	if res.IsError {
		t.Fatalf("tool error: %+v", res.Content)
	}
	section, _ := out["atRiskAppointments"].(map[string]any)
	items, _ := section["items"].([]any)
	if len(items) != 1 || section["complete"] != true {
		t.Fatalf("at risk = %v", section)
	}
	item, _ := items[0].(map[string]any)
	sources, _ := item["sources"].([]any)
	if item["appointmentId"] != "appt-1" || item["rank"] != float64(1) || len(sources) != 1 || item["minutesPastWindowStart"] != float64(130) {
		t.Fatalf("item = %v", item)
	}
	for _, name := range []string{"dwellOutliers", "blockedMoves"} {
		sec, _ := out[name].(map[string]any)
		if o, _ := sec["omitted"].(string); !strings.Contains(o, "YARD_MANAGEMENT_MCP_ENDPOINT") {
			t.Errorf("%s.omitted = %q, want the not-configured reason", name, o)
		}
	}
}

func TestProposeRescheduleAppointment_ReturnsTheChangeWithoutAToken(t *testing.T) {
	res, out := callYard(t, yardDockServer(t), "propose_reschedule_appointment", `{"siteId":"WH1"}`)
	if res.IsError {
		t.Fatalf("tool error: %+v", res.Content)
	}
	slot, _ := out["proposedSlot"].(map[string]any)
	appt, _ := out["appointment"].(map[string]any)
	if appt["appointmentId"] != "appt-1" || slot["doorCode"] != "D1" || slot["windowStart"] != "2026-12-02T15:30:00Z" || slot["windowEnd"] != "2026-12-02T16:30:00Z" {
		t.Fatalf("proposal = %v", out)
	}
	raw, _ := json.Marshal(out)
	for _, forbidden := range []string{`"token"`, `"proposalId"`, `"expiresAt"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Errorf("the token-less tool answered %s: %s", forbidden, raw)
		}
	}
	if adv, _ := out["advisory"].(string); !strings.Contains(adv, "no confirmation token") {
		t.Errorf("advisory = %q", adv)
	}
}

func TestProposeRescheduleAppointment_RejectsBadInputAndUnknownArguments(t *testing.T) {
	url := yardDockServer(t)
	if res, _ := callYard(t, url, "propose_reschedule_appointment", `{"siteId":""}`); !res.IsError {
		t.Error("a blank siteId must be a tool error")
	}
	if res, _ := callYard(t, url, "propose_reschedule_appointment", `{"siteId":"WH1","appointmentId":"appt-9"}`); !res.IsError {
		t.Error("an appointment that is not at risk must be a tool error")
	}
	if res, _ := callYard(t, url, "propose_reschedule_appointment", `{"siteId":"WH1","approvedBy":"me"}`); !res.IsError {
		t.Error("an unknown argument must be refused: an MCP caller cannot approve")
	}
	if res, _ := callYard(t, url, "get_yard_dock_brief", `{"siteId":""}`); !res.IsError {
		t.Error("a blank siteId must be a tool error")
	}
}
