package policy

import (
	"reflect"
	"testing"
	"time"
)

var ydbNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func tptr(t time.Time) *time.Time { return &t }

func TestBuildYardDockBrief_RanksAtRiskAppointmentsBySoonestWindowThenLateness(t *testing.T) {
	in := YardDockInputs{SiteId: "WH1", AsOf: ydbNow, AtRisk: []AtRiskAppointment{
		{AppointmentId: "appt-c", DoorCode: "D3", WindowStart: ydbNow.Add(3 * time.Hour), WindowEnd: ydbNow.Add(4 * time.Hour), AtRiskCause: "LATE_ETA", ETAAt: tptr(ydbNow.Add(5 * time.Hour)), Version: 2},
		{AppointmentId: "appt-b", DoorCode: "D2", WindowStart: ydbNow.Add(1 * time.Hour), WindowEnd: ydbNow.Add(2 * time.Hour), AtRiskCause: "DOOR_REASSIGNED_OVERLAP", Version: 1},
		{AppointmentId: "appt-a", DoorCode: "D1", WindowStart: ydbNow.Add(1 * time.Hour), WindowEnd: ydbNow.Add(2 * time.Hour), AtRiskCause: "LATE_ETA", ETAAt: tptr(ydbNow.Add(2*time.Hour + 30*time.Minute)), Version: 4},
	}}
	got := BuildYardDockBrief(in)
	var ids []string
	for _, a := range got.AtRisk {
		ids = append(ids, a.AppointmentId)
	}
	// same windowStart: the later carrier first (appt-a is 90 min past its start), then appt-b (no ETA), then appt-c.
	if want := []string{"appt-a", "appt-b", "appt-c"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("order = %v, want %v", ids, want)
	}
	for i, a := range got.AtRisk {
		if a.Rank != i+1 {
			t.Errorf("rank[%d] = %d, want %d", i, a.Rank, i+1)
		}
	}
	if got.AtRisk[0].MinutesPastWindowStart == nil || *got.AtRisk[0].MinutesPastWindowStart != 90 {
		t.Errorf("appt-a minutesPastWindowStart = %v, want 90 (the ETA minus the window start, verbatim)", got.AtRisk[0].MinutesPastWindowStart)
	}
	if got.AtRisk[1].MinutesPastWindowStart != nil {
		t.Errorf("appt-b has no ETA: minutesPastWindowStart = %v, want nil (never estimated)", got.AtRisk[1].MinutesPastWindowStart)
	}
}

func TestBuildYardDockBrief_AtRiskItemsNameTheirDoorTrailersAndSources(t *testing.T) {
	in := YardDockInputs{SiteId: "WH1", AsOf: ydbNow,
		AtRisk: []AtRiskAppointment{{AppointmentId: "appt-1", DoorCode: "D1", WindowStart: ydbNow, WindowEnd: ydbNow.Add(time.Hour), AtRiskCause: "LATE_ETA", Version: 3}},
		Trailers: []YardTrailerReading{
			{TrailerId: "trl-2", UnitNumber: "U2", AppointmentId: "appt-1", LocationCode: "SPOT-9", State: "PARKED"},
			{TrailerId: "trl-1", UnitNumber: "U1", AppointmentId: "appt-1", LocationCode: "D1", State: "DOCKED", Hold: "DAMAGED"},
			{TrailerId: "trl-3", UnitNumber: "U3", AppointmentId: "appt-other", LocationCode: "SPOT-1", State: "PARKED"},
		}}
	a := BuildYardDockBrief(in).AtRisk[0]
	if len(a.Trailers) != 2 || a.Trailers[0].TrailerId != "trl-1" || a.Trailers[1].TrailerId != "trl-2" {
		t.Fatalf("trailers = %+v, want trl-1 then trl-2 (sorted by id, only this appointment's)", a.Trailers)
	}
	if a.Trailers[0].Hold != "DAMAGED" || a.Trailers[0].LocationCode != "D1" {
		t.Errorf("trailer reading changed: %+v", a.Trailers[0])
	}
	want := []YardDockSource{
		{Tool: "dock-scheduling list_at_risk_appointments", IDs: []string{"appt-1"}},
		{Tool: "yard-management get_yard_board", IDs: []string{"trl-1", "trl-2"}},
	}
	if !reflect.DeepEqual(a.Sources, want) {
		t.Errorf("sources = %+v, want %+v", a.Sources, want)
	}
	if a.DoorCode != "D1" || a.Version != 3 || a.Cause != "LATE_ETA" {
		t.Errorf("item = %+v", a)
	}
}

func TestBuildYardDockBrief_AtRiskWithoutATrailerCitesOnlyTheDockRead(t *testing.T) {
	a := BuildYardDockBrief(YardDockInputs{AsOf: ydbNow, AtRisk: []AtRiskAppointment{{AppointmentId: "appt-1", DoorCode: "D1"}}}).AtRisk[0]
	if len(a.Sources) != 1 || len(a.Trailers) != 0 {
		t.Fatalf("sources=%+v trailers=%+v, want only the dock source", a.Sources, a.Trailers)
	}
}

func TestBuildYardDockBrief_TrailerDwellOutliersUseTheSitePolicyThreshold(t *testing.T) {
	in := YardDockInputs{SiteId: "WH1", AsOf: ydbNow, DwellThresholds: map[string]int{"DRY_VAN": 240, "REEFER": 120},
		Trailers: []YardTrailerReading{
			{TrailerId: "trl-ok", Kind: "DRY_VAN", ArrivedAt: ydbNow.Add(-240 * time.Minute)},                    // exactly the threshold: not an outlier
			{TrailerId: "trl-a", Kind: "DRY_VAN", ArrivedAt: ydbNow.Add(-300 * time.Minute), LocationCode: "S1"}, // +60
			{TrailerId: "trl-b", Kind: "REEFER", ArrivedAt: ydbNow.Add(-400 * time.Minute), LocationCode: "S2"},  // +280
			{TrailerId: "trl-nokind", Kind: "FLATBED", ArrivedAt: ydbNow.Add(-9000 * time.Minute)},               // no threshold: never invented
			{TrailerId: "trl-nodate", Kind: "DRY_VAN"},                                                           // no arrival: unknown, not an outlier
		}}
	got := BuildYardDockBrief(in).DwellOutliers
	if len(got) != 2 {
		t.Fatalf("outliers = %+v, want 2", got)
	}
	if got[0].TrailerId != "trl-b" || got[0].DwellMinutes != 400 || got[0].ThresholdMinutes != 120 || got[0].ExcessMinutes != 280 || got[0].Rank != 1 || got[0].Scope != DwellScopeTrailer {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].TrailerId != "trl-a" || got[1].ExcessMinutes != 60 || got[1].Rank != 2 {
		t.Errorf("second = %+v", got[1])
	}
	want := []YardDockSource{{Tool: "yard-management get_yard_board", IDs: []string{"trl-b"}}, {Tool: "yard-management get_yard_policy", IDs: []string{"WH1"}}}
	if !reflect.DeepEqual(got[0].Sources, want) {
		t.Errorf("sources = %+v, want %+v", got[0].Sources, want)
	}
}

func TestBuildYardDockBrief_ReportRowsAboveTheThresholdAreKindOutliers(t *testing.T) {
	in := YardDockInputs{SiteId: "WH1", AsOf: ydbNow, DwellThresholds: map[string]int{"DRY_VAN": 240, "REEFER": 120},
		DwellRows: []DwellRowReading{
			{Kind: "DRY_VAN", Trailers: 4, MaxDwellMinutes: 240},
			{Kind: "REEFER", Trailers: 2, MaxDwellMinutes: 200},
			{Kind: "FLATBED", Trailers: 1, MaxDwellMinutes: 9999},
		}}
	got := BuildYardDockBrief(in).DwellOutliers
	if len(got) != 1 || got[0].Scope != DwellScopeKind || got[0].Kind != "REEFER" || got[0].ExcessMinutes != 80 || got[0].DwellMinutes != 200 {
		t.Fatalf("outliers = %+v, want only the REEFER kind row", got)
	}
	if got[0].Sources[0].Tool != "yard-management get_yard_dwell_report" || !reflect.DeepEqual(got[0].Sources[0].IDs, []string{"REEFER"}) {
		t.Errorf("sources = %+v", got[0].Sources)
	}
}

func TestBuildYardDockBrief_OutliersTieBreakIsDeterministic(t *testing.T) {
	in := YardDockInputs{AsOf: ydbNow, DwellThresholds: map[string]int{"DRY_VAN": 10}, Trailers: []YardTrailerReading{
		{TrailerId: "trl-b", Kind: "DRY_VAN", ArrivedAt: ydbNow.Add(-60 * time.Minute)},
		{TrailerId: "trl-a", Kind: "DRY_VAN", ArrivedAt: ydbNow.Add(-60 * time.Minute)},
	}}
	got := BuildYardDockBrief(in).DwellOutliers
	if got[0].TrailerId != "trl-a" || got[1].TrailerId != "trl-b" {
		t.Fatalf("tie must break by id: %+v", got)
	}
}

func TestBuildYardDockBrief_HoldsBlockingOpenMoves(t *testing.T) {
	due := ydbNow.Add(30 * time.Minute)
	in := YardDockInputs{SiteId: "WH1", AsOf: ydbNow,
		Trailers: []YardTrailerReading{
			{TrailerId: "trl-1", UnitNumber: "U1", Hold: "SEAL_BROKEN", LocationCode: "SPOT-1"},
			{TrailerId: "trl-2", UnitNumber: "U2", Hold: "QUALITY", LocationCode: "SPOT-2"},
			{TrailerId: "trl-3", UnitNumber: "U3", LocationCode: "SPOT-3"}, // no hold
		},
		Moves: []YardMoveReading{
			{MoveId: "mv-3", TrailerId: "trl-3", State: "REQUESTED", ToCode: "D1", ToKind: "DOOR"}, // trailer not held
			{MoveId: "mv-2", TrailerId: "trl-2", State: "CLAIMED", ToCode: "SPOT-5", ToKind: "SPOT", RequestedAt: ydbNow.Add(-10 * time.Minute)},
			{MoveId: "mv-1", TrailerId: "trl-1", State: "REQUESTED", ToCode: "D2", ToKind: "DOOR", DueBy: &due, RequestedAt: ydbNow.Add(-5 * time.Minute), Band: 1},
			{MoveId: "mv-4", TrailerId: "trl-gone", State: "REQUESTED", ToCode: "D2", ToKind: "DOOR"}, // trailer unknown to the board
		}}
	got := BuildYardDockBrief(in).BlockedMoves
	if len(got) != 2 {
		t.Fatalf("blocked = %+v, want 2", got)
	}
	// due time first (nil last), so mv-1 (due) before mv-2 (no due time).
	if got[0].MoveId != "mv-1" || got[1].MoveId != "mv-2" || got[0].Rank != 1 || got[1].Rank != 2 {
		t.Fatalf("order = %+v", got)
	}
	if got[0].Hold != "SEAL_BROKEN" || got[0].TrailerId != "trl-1" || got[0].UnitNumber != "U1" || got[0].DestinationCode != "D2" || got[0].DueBy == nil {
		t.Errorf("first = %+v", got[0])
	}
	if got[0].ReasonCode != ReasonHoldBlocksDoorMove || got[1].ReasonCode != ReasonHoldOnTrailerWithOpenMove {
		t.Errorf("reason codes = %q, %q", got[0].ReasonCode, got[1].ReasonCode)
	}
	want := []YardDockSource{{Tool: "yard-management list_moves", IDs: []string{"mv-1"}}, {Tool: "yard-management get_yard_board", IDs: []string{"trl-1"}}}
	if !reflect.DeepEqual(got[0].Sources, want) {
		t.Errorf("sources = %+v, want %+v", got[0].Sources, want)
	}
}

func TestBuildYardDockBrief_ClosedMovesAreNotBlocked(t *testing.T) {
	in := YardDockInputs{AsOf: ydbNow,
		Trailers: []YardTrailerReading{{TrailerId: "trl-1", Hold: "DAMAGED"}},
		Moves:    []YardMoveReading{{MoveId: "mv-1", TrailerId: "trl-1", State: "COMPLETED"}, {MoveId: "mv-2", TrailerId: "trl-1", State: "CANCELLED"}}}
	if got := BuildYardDockBrief(in).BlockedMoves; len(got) != 0 {
		t.Fatalf("a completed or cancelled move is not blocked: %+v", got)
	}
}

func TestBuildYardDockBrief_EmptyInputGivesEmptyNonNilSections(t *testing.T) {
	got := BuildYardDockBrief(YardDockInputs{AsOf: ydbNow})
	if got.AtRisk == nil || got.DwellOutliers == nil || got.BlockedMoves == nil {
		t.Fatalf("sections must be empty, not nil: %+v", got)
	}
}
