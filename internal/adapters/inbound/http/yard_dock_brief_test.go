package http_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	inboundhttp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/http"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

func getRoute(t *testing.T, h *inboundhttp.Handlers, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	inboundhttp.NewRouter(h, "t").ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func ydBriefHandlers(dock *ydDock, yard *ydYard) *inboundhttp.Handlers {
	b := &usecases.YardDockBrief{Now: func() time.Time { return ydT0 }}
	if dock != nil {
		b.Dock = dock
	}
	if yard != nil {
		b.Yard = yard
	}
	return &inboundhttp.Handlers{DailyBrief: newTestDailyBrief(), YardDockBrief: b}
}

type ydBriefSource struct {
	Tool string   `json:"tool"`
	IDs  []string `json:"ids"`
}

type ydBriefBody struct {
	SiteId string `json:"siteId"`
	AtRisk struct {
		Complete bool `json:"complete"`
		Count    int  `json:"count"`
		Items    []struct {
			Rank                   int    `json:"rank"`
			AppointmentId          string `json:"appointmentId"`
			MinutesPastWindowStart *int   `json:"minutesPastWindowStart"`
			Trailers               []struct {
				TrailerId string `json:"trailerId"`
			} `json:"trailers"`
			Sources []ydBriefSource `json:"sources"`
		} `json:"items"`
	} `json:"atRiskAppointments"`
	Dwell struct {
		Items []struct {
			Scope         string `json:"scope"`
			ExcessMinutes int    `json:"excessMinutes"`
		} `json:"items"`
	} `json:"dwellOutliers"`
	Blocked struct {
		Items []struct {
			MoveId     string `json:"moveId"`
			ReasonCode string `json:"reasonCode"`
			Hold       string `json:"hold"`
		} `json:"items"`
	} `json:"blockedMoves"`
}

func ydBriefOK(t *testing.T) ydBriefBody {
	t.Helper()
	trailer := &ports.YardTrailer{TrailerID: "trl-1", UnitNumber: "U1", Kind: "DRY_VAN", State: "PARKED", ArrivedAt: ydT0.Add(-600 * time.Minute), Hold: ydStr("DAMAGED"), AppointmentID: ydStr("appt-1")}
	yard := &ydYard{
		board:  ports.YardBoard{Spots: []ports.YardBoardSlot{{Code: "SPOT-1", Kind: "SPOT", Trailer: trailer}}},
		policy: ports.YardPolicy{DwellThresholdMinutes: map[string]int{"DRY_VAN": 240}},
		moves:  []ports.YardMove{{MoveID: "mv-1", TrailerID: "trl-1", State: "REQUESTED", To: ports.YardLocation{Code: "D1", Kind: "DOOR"}, RequestedAt: ydT0.Add(-time.Minute)}},
	}
	rec := getRoute(t, ydBriefHandlers(ydDockFixture(), yard), "/yard-dock-brief?siteId=WH1")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var out ydBriefBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestYardDockBriefRoute_AtRiskItemsCiteTheirSourcesAndTrailers(t *testing.T) {
	out := ydBriefOK(t)
	if out.SiteId != "WH1" || !out.AtRisk.Complete || out.AtRisk.Count != 1 {
		t.Fatalf("brief = %+v", out)
	}
	a := out.AtRisk.Items[0]
	if a.Rank != 1 || a.AppointmentId != "appt-1" || len(a.Trailers) != 1 || len(a.Sources) != 2 || a.Sources[0].Tool != "dock-scheduling list_at_risk_appointments" {
		t.Fatalf("at risk = %+v", a)
	}
	if a.MinutesPastWindowStart == nil || *a.MinutesPastWindowStart != 130 {
		t.Fatalf("minutesPastWindowStart = %v, want 130 (ETA 15:10 minus window start 13:00)", a.MinutesPastWindowStart)
	}
}

func TestYardDockBriefRoute_DwellAndBlockedSections(t *testing.T) {
	out := ydBriefOK(t)
	if len(out.Dwell.Items) != 1 || out.Dwell.Items[0].Scope != "trailer" || out.Dwell.Items[0].ExcessMinutes != 360 {
		t.Fatalf("dwell = %+v", out.Dwell)
	}
	if len(out.Blocked.Items) != 1 || out.Blocked.Items[0].MoveId != "mv-1" || out.Blocked.Items[0].ReasonCode != "hold_blocks_door_move" || out.Blocked.Items[0].Hold != "DAMAGED" {
		t.Fatalf("blocked = %+v", out.Blocked)
	}
}

func TestYardDockBriefRoute_StatusMapping(t *testing.T) {
	if rec := getRoute(t, &inboundhttp.Handlers{DailyBrief: newTestDailyBrief()}, "/yard-dock-brief?siteId=WH1"); rec.Code != 503 {
		t.Errorf("not wired = %d, want 503", rec.Code)
	}
	empty := &inboundhttp.Handlers{DailyBrief: newTestDailyBrief(), YardDockBrief: &usecases.YardDockBrief{}}
	if rec := getRoute(t, empty, "/yard-dock-brief?siteId=WH1"); rec.Code != 503 {
		t.Errorf("no upstream = %d, want 503", rec.Code)
	}
	if rec := getRoute(t, ydBriefHandlers(ydDockFixture(), nil), "/yard-dock-brief"); rec.Code != 400 {
		t.Errorf("no siteId = %d, want 400", rec.Code)
	}
	down := ydDockFixture()
	down.err = errors.New("down")
	if rec := getRoute(t, ydBriefHandlers(down, nil), "/yard-dock-brief?siteId=WH1"); rec.Code != 502 {
		t.Errorf("all reads failed = %d %s, want 502", rec.Code, rec.Body)
	}
}

func TestYardDockBriefRoute_OmittedSectionsAreSaidNotHidden(t *testing.T) {
	rec := getRoute(t, ydBriefHandlers(ydDockFixture(), nil), "/yard-dock-brief?siteId=WH1")
	if rec.Code != 200 {
		t.Fatalf("status = %d %s", rec.Code, rec.Body)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"dwellOutliers", "blockedMoves"} {
		sec, _ := out[name].(map[string]any)
		if o, _ := sec["omitted"].(string); !strings.Contains(o, "YARD_MANAGEMENT_MCP_ENDPOINT") {
			t.Errorf("%s.omitted = %q", name, o)
		}
		if sec["items"] == nil || sec["notes"] == nil {
			t.Errorf("%s items/notes must be arrays, not null: %v", name, sec)
		}
	}
}
