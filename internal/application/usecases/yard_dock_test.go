package usecases_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// ---- fakes: the two yard peers (no real peer, no network) --------------------

var ydNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ydAt(h, m int) time.Time { return time.Date(2026, 12, 2, h, m, 0, 0, time.UTC) }
func sp(s string) *string     { return &s }

// fakeDock embeds the port so only the reads a test needs are written.
type fakeDock struct {
	ports.DockSchedulingClient
	mu          sync.Mutex
	pages       []ports.DockAppointmentPage // list_at_risk pages, served in order by cursor
	atRiskErr   error
	calendar    ports.DockCalendar
	calendarErr error
	free        map[string][]ports.DockSpan // door -> free windows
	availErr    map[string]error
	availCalls  []string
	minutesSeen []int
}

func (f *fakeDock) ListAtRiskAppointments(_ context.Context, _ string, _ int, cursor string) (ports.DockAppointmentPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.atRiskErr != nil {
		return ports.DockAppointmentPage{}, f.atRiskErr
	}
	idx := 0
	if cursor != "" {
		fmt.Sscanf(cursor, "p%d", &idx)
	}
	if idx >= len(f.pages) {
		return ports.DockAppointmentPage{}, nil
	}
	p := f.pages[idx]
	if idx+1 < len(f.pages) {
		p.NextCursor = fmt.Sprintf("p%d", idx+1)
	}
	return p, nil
}

func (f *fakeDock) GetDockCalendar(context.Context, string) (ports.DockCalendar, error) {
	return f.calendar, f.calendarErr
}

func (f *fakeDock) GetDoorAvailability(_ context.Context, door string, _, _ time.Time, minutes int) (ports.DockDoorAvailability, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.availCalls = append(f.availCalls, door)
	f.minutesSeen = append(f.minutesSeen, minutes)
	if err := f.availErr[door]; err != nil {
		return ports.DockDoorAvailability{}, err
	}
	return ports.DockDoorAvailability{DoorCode: door, FreeWindows: f.free[door]}, nil
}

func atRiskAppt(id, door string, start, end time.Time, eta *time.Time, version int) ports.DockAppointment {
	a := ports.DockAppointment{AppointmentID: id, SiteID: "WH1", DoorCode: door, State: "BOOKED", AtRisk: true, AtRiskCause: sp("LATE_ETA"), Version: version, WindowStart: start, WindowEnd: end, Direction: "INBOUND", CarrierSCAC: sp("ACMF")}
	if eta != nil {
		a.ETA = &ports.DockETA{ETAAt: *eta}
	}
	return a
}

func span(s, e time.Time) ports.DockSpan { return ports.DockSpan{Start: s, End: e} }

// fakeYard embeds the port; each field is the answer of one read.
type fakeYard struct {
	ports.YardManagementClient
	board      ports.YardBoard
	boardErr   error
	policy     ports.YardPolicy
	policyErr  error
	report     ports.YardDwellReport
	reportErr  error
	moves      map[string][]ports.YardMove // state -> moves
	movesErr   error
	movePagesN int // when > 0 every list_moves answers a next cursor (page bound)
}

func (f *fakeYard) GetYardBoard(context.Context, string) (ports.YardBoard, error) {
	return f.board, f.boardErr
}
func (f *fakeYard) GetYardPolicy(context.Context, string) (ports.YardPolicy, error) {
	return f.policy, f.policyErr
}
func (f *fakeYard) GetYardDwellReport(context.Context, time.Time, time.Time, string) (ports.YardDwellReport, error) {
	return f.report, f.reportErr
}
func (f *fakeYard) ListMoves(_ context.Context, q ports.YardMoveQuery) (ports.YardMovePage, error) {
	if f.movesErr != nil {
		return ports.YardMovePage{}, f.movesErr
	}
	p := ports.YardMovePage{Items: f.moves[q.State]}
	if f.movePagesN > 0 {
		p.NextCursor = "more"
	}
	return p, nil
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func yardWithHeldTrailer() *fakeYard {
	trailer := &ports.YardTrailer{TrailerID: "trl-1", UnitNumber: "U1", Kind: "DRY_VAN", State: "PARKED", ArrivedAt: ydNow.Add(-600 * time.Minute), Hold: sp("DAMAGED"), AppointmentID: sp("appt-1"), Location: &ports.YardLocation{Code: "SPOT-1", Kind: "SPOT"}}
	return &fakeYard{
		board:  ports.YardBoard{SiteID: "WH1", Spots: []ports.YardBoardSlot{{Code: "SPOT-1", Kind: "SPOT", Trailer: trailer}}},
		policy: ports.YardPolicy{DwellThresholdMinutes: map[string]int{"DRY_VAN": 240}},
		report: ports.YardDwellReport{Rows: []ports.YardDwellRow{{Kind: "DRY_VAN", Trailers: 3, MaxDwellMinutes: 300}}},
		moves:  map[string][]ports.YardMove{"REQUESTED": {{MoveID: "mv-1", TrailerID: "trl-1", State: "REQUESTED", To: ports.YardLocation{Code: "D1", Kind: "DOOR"}, RequestedAt: ydNow.Add(-5 * time.Minute)}}},
	}
}

func dockWithTwoAtRisk() *fakeDock {
	eta := ydAt(15, 10)
	return &fakeDock{
		pages: []ports.DockAppointmentPage{{Items: []ports.DockAppointment{
			atRiskAppt("appt-2", "D2", ydAt(14, 0), ydAt(15, 0), nil, 2),
			atRiskAppt("appt-1", "D1", ydAt(13, 0), ydAt(14, 0), &eta, 4),
		}}},
		calendar: ports.DockCalendar{Settings: ports.DockCalendarSettings{SlotGranularityMinutes: 30}},
		free: map[string][]ports.DockSpan{
			"D1": {span(ydAt(13, 0), ydAt(18, 0))},
			"D2": {span(ydAt(14, 0), ydAt(20, 0))},
		},
	}
}

// ---- the brief ---------------------------------------------------------------

func newBrief(dock ports.DockSchedulingClient, yard ports.YardManagementClient) *usecases.YardDockBrief {
	b := &usecases.YardDockBrief{Now: func() time.Time { return ydNow }}
	if dock != nil {
		b.Dock = dock
	}
	if yard != nil {
		b.Yard = yard
	}
	return b
}

func TestYardDockBriefCorrelatesBothYardsAndRanksEverySection(t *testing.T) {
	got, err := newBrief(dockWithTwoAtRisk(), yardWithHeldTrailer()).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got.SiteId != "WH1" || !got.GeneratedAt.Equal(ydNow) {
		t.Fatalf("header = %+v", got)
	}
	if len(got.Brief.AtRisk) != 2 || got.Brief.AtRisk[0].AppointmentId != "appt-1" || got.Brief.AtRisk[0].Rank != 1 {
		t.Fatalf("at risk = %+v", got.Brief.AtRisk)
	}
	if tr := got.Brief.AtRisk[0].Trailers; len(tr) != 1 || tr[0].TrailerId != "trl-1" || tr[0].Hold != "DAMAGED" {
		t.Errorf("trailers of appt-1 = %+v", tr)
	}
	if len(got.Brief.DwellOutliers) != 2 {
		t.Fatalf("dwell outliers = %+v, want the trailer (600 > 240) and the kind row (300 > 240)", got.Brief.DwellOutliers)
	}
	if len(got.Brief.BlockedMoves) != 1 || got.Brief.BlockedMoves[0].MoveId != "mv-1" || got.Brief.BlockedMoves[0].ReasonCode != policy.ReasonHoldBlocksDoorMove {
		t.Fatalf("blocked = %+v", got.Brief.BlockedMoves)
	}
}

func TestYardDockBriefHealthySectionsAreCompleteAndUnannotated(t *testing.T) {
	got, err := newBrief(dockWithTwoAtRisk(), yardWithHeldTrailer()).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, s := range []usecases.YardDockSection{got.AtRiskStatus, got.DwellOutliersStatus, got.BlockedMovesStatus} {
		if s.Omitted != "" || !s.Complete || len(s.Notes) != 0 {
			t.Errorf("a healthy section = %+v", s)
		}
	}
}

func TestYardDockBriefValidatesAndRequiresAnUpstream(t *testing.T) {
	var none *usecases.YardDockBrief
	if _, err := none.Execute(context.Background(), "WH1"); !errors.Is(err, usecases.ErrYardDockNotConfigured) {
		t.Errorf("nil use case err = %v", err)
	}
	if _, err := (&usecases.YardDockBrief{}).Execute(context.Background(), "WH1"); !errors.Is(err, usecases.ErrYardDockNotConfigured) {
		t.Errorf("no upstream err = %v", err)
	}
	for name, site := range map[string]string{"blank": "  ", "empty": "", "control": "WH\n1", "padded": " WH1", "long": strings.Repeat("x", 129)} {
		if _, err := newBrief(dockWithTwoAtRisk(), nil).Execute(context.Background(), site); !errors.Is(err, usecases.ErrInvalidInput) {
			t.Errorf("%s siteId: err = %v, want ErrInvalidInput", name, err)
		}
	}
}

func TestYardDockBriefWithOnlyOneUpstreamOmitsTheOtherSectionsWithTheReason(t *testing.T) {
	dockOnly, err := newBrief(dockWithTwoAtRisk(), nil).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatal(err)
	}
	if len(dockOnly.Brief.AtRisk) != 2 || dockOnly.AtRiskStatus.Omitted != "" {
		t.Errorf("dock-only at risk = %+v / %+v", dockOnly.Brief.AtRisk, dockOnly.AtRiskStatus)
	}
	for _, s := range []usecases.YardDockSection{dockOnly.DwellOutliersStatus, dockOnly.BlockedMovesStatus} {
		if !strings.Contains(s.Omitted, "YARD_MANAGEMENT_MCP_ENDPOINT") {
			t.Errorf("a section that needs yard-management says %q", s.Omitted)
		}
	}
	yardOnly, err := newBrief(nil, yardWithHeldTrailer()).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(yardOnly.AtRiskStatus.Omitted, "DOCK_SCHEDULING_MCP_ENDPOINT") || len(yardOnly.Brief.AtRisk) != 0 {
		t.Errorf("yard-only at risk = %+v / %+v", yardOnly.Brief.AtRisk, yardOnly.AtRiskStatus)
	}
	if len(yardOnly.Brief.BlockedMoves) != 1 || len(yardOnly.Brief.DwellOutliers) == 0 {
		t.Errorf("yard-only brief = %+v", yardOnly.Brief)
	}
}

func briefWith(t *testing.T, mutate func(*fakeYard)) usecases.YardDockBriefResult {
	t.Helper()
	yard := yardWithHeldTrailer()
	mutate(yard)
	got, err := newBrief(dockWithTwoAtRisk(), yard).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatalf("one failing read must not fail the brief: %v", err)
	}
	return got
}

var errBoom = errors.New("boom")

func TestYardDockBriefWithoutAPolicyJudgesNoDwellButKeepsTheRest(t *testing.T) {
	got := briefWith(t, func(y *fakeYard) { y.policyErr = errBoom })
	if !strings.Contains(got.DwellOutliersStatus.Omitted, "get_yard_policy") || len(got.Brief.DwellOutliers) != 0 {
		t.Errorf("dwell without a policy = %+v / %+v", got.DwellOutliersStatus, got.Brief.DwellOutliers)
	}
	if len(got.Brief.BlockedMoves) != 1 || len(got.Brief.AtRisk) != 2 {
		t.Errorf("the other sections must survive: %+v", got.Brief)
	}
}

func TestYardDockBriefWithoutABoardSaysWhatItCouldNotJudge(t *testing.T) {
	got := briefWith(t, func(y *fakeYard) { y.boardErr = errBoom })
	if len(got.AtRiskStatus.Notes) != 1 || !strings.Contains(got.AtRiskStatus.Notes[0], "no trailers are attached") {
		t.Errorf("at-risk notes = %v", got.AtRiskStatus.Notes)
	}
	if !strings.Contains(got.BlockedMovesStatus.Omitted, "no hold is known") {
		t.Errorf("blocked moves without a board = %q", got.BlockedMovesStatus.Omitted)
	}
	if len(got.DwellOutliersStatus.Notes) != 1 || len(got.Brief.DwellOutliers) != 1 || got.Brief.DwellOutliers[0].Scope != policy.DwellScopeKind {
		t.Errorf("dwell without a board keeps the kind rows: %+v / %+v", got.DwellOutliersStatus, got.Brief.DwellOutliers)
	}
}

func TestYardDockBriefWithNeitherBoardNorReportOmitsTheDwellSection(t *testing.T) {
	got := briefWith(t, func(y *fakeYard) { y.boardErr, y.reportErr = errBoom, errBoom })
	if !strings.Contains(got.DwellOutliersStatus.Omitted, "both failed") {
		t.Errorf("dwell with neither board nor report = %q", got.DwellOutliersStatus.Omitted)
	}
}

func TestYardDockBriefWithoutTheReportKeepsTheTrailerOutliers(t *testing.T) {
	got := briefWith(t, func(y *fakeYard) { y.reportErr = errBoom })
	if len(got.DwellOutliersStatus.Notes) != 1 || len(got.Brief.DwellOutliers) != 1 || got.Brief.DwellOutliers[0].Scope != policy.DwellScopeTrailer {
		t.Errorf("dwell without the report keeps the trailers: %+v / %+v", got.DwellOutliersStatus, got.Brief.DwellOutliers)
	}
}

func TestYardDockBriefWithoutMovesOmitsTheBlockedSection(t *testing.T) {
	got := briefWith(t, func(y *fakeYard) { y.movesErr = errBoom })
	if !strings.Contains(got.BlockedMovesStatus.Omitted, "list_moves") {
		t.Errorf("blocked moves without list_moves = %q", got.BlockedMovesStatus.Omitted)
	}
}

func TestYardDockBriefEveryReadFailingIsAnErrorNotAnAllClear(t *testing.T) {
	boom := errors.New("down")
	dock := dockWithTwoAtRisk()
	dock.atRiskErr = boom
	yard := &fakeYard{boardErr: boom, policyErr: boom, reportErr: boom, movesErr: boom}
	if _, err := newBrief(dock, yard).Execute(context.Background(), "WH1"); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the upstream failure", err)
	}
	if _, err := newBrief(dock, nil).Execute(context.Background(), "WH1"); !errors.Is(err, boom) {
		t.Fatalf("dock-only err = %v", err)
	}
}

func TestYardDockBriefPageBoundsAreReportedNotHidden(t *testing.T) {
	dock := &fakeDock{}
	for i := 0; i < 8; i++ {
		dock.pages = append(dock.pages, ports.DockAppointmentPage{Items: []ports.DockAppointment{atRiskAppt(fmt.Sprintf("appt-%d", i), "D1", ydAt(13, 0), ydAt(14, 0), nil, 1)}})
	}
	yard := yardWithHeldTrailer()
	yard.movePagesN = 1
	got, err := newBrief(dock, yard).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatal(err)
	}
	if got.AtRiskStatus.Complete || len(got.Brief.AtRisk) != 5 {
		t.Errorf("at risk complete=%t items=%d, want a lower bound of 5 pages", got.AtRiskStatus.Complete, len(got.Brief.AtRisk))
	}
	if got.BlockedMovesStatus.Complete {
		t.Error("blocked moves claim to be complete past the page bound")
	}
}

func TestYardDockBriefFlattensBoardTrailersOnceWhereverTheySit(t *testing.T) {
	tr := func(id string) *ports.YardTrailer {
		return &ports.YardTrailer{TrailerID: id, Kind: "DRY_VAN", Location: nil, ArrivedAt: ydNow.Add(-500 * time.Minute)}
	}
	yard := &fakeYard{
		board: ports.YardBoard{
			Doors:  []ports.YardBoardSlot{{Code: "D1", Kind: "DOOR", Trailer: tr("trl-a")}, {Code: "D2", Kind: "DOOR"}},
			Spots:  []ports.YardBoardSlot{{Code: "S1", Kind: "SPOT", Trailer: tr("trl-a")}},
			InMove: []ports.YardTrailer{*tr("trl-b"), *tr("trl-a")},
		},
		policy: ports.YardPolicy{DwellThresholdMinutes: map[string]int{"DRY_VAN": 60}},
	}
	got, err := newBrief(nil, yard).Execute(context.Background(), "WH1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Brief.DwellOutliers) != 2 {
		t.Fatalf("outliers = %+v, want trl-a and trl-b once each", got.Brief.DwellOutliers)
	}
	if got.Brief.DwellOutliers[0].LocationCode != "D1" {
		t.Errorf("a trailer with no location of its own takes its slot's code: %+v", got.Brief.DwellOutliers[0])
	}
}

// ---- the reschedule outlook --------------------------------------------------

func newOutlook2(t *testing.T, dock *fakeDock, yard ports.YardManagementClient) *usecases.RescheduleOutlook {
	t.Helper()
	b := &usecases.YardDockBrief{Dock: dock, Now: func() time.Time { return ydNow }}
	if yard != nil {
		b.Yard = yard
	}
	o, err := usecases.NewRescheduleOutlook(b, quiet(), func() time.Time { return ydNow })
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestNewRescheduleOutlookNeedsTheDockPort(t *testing.T) {
	for name, b := range map[string]*usecases.YardDockBrief{"nil brief": nil, "no dock": {Yard: &fakeYard{}}} {
		if _, err := usecases.NewRescheduleOutlook(b, nil, nil); !errors.Is(err, usecases.ErrDockSchedulingNotConfigured) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := usecases.NewRescheduleOutlook(&usecases.YardDockBrief{Dock: &fakeDock{}}, nil, nil); err != nil {
		t.Errorf("defaults (logger, clock) must be accepted: %v", err)
	}
}

func TestRescheduleOutlookChoosesTheTopRankedAppointmentAndItsNextSlotOnTheSameDoor(t *testing.T) {
	dock := dockWithTwoAtRisk()
	got, err := newOutlook2(t, dock, yardWithHeldTrailer()).Execute(context.Background(), usecases.RescheduleInput{SiteId: "WH1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	p := got.Proposal
	// appt-1 (window 13:00, ETA 15:10) outranks appt-2 (14:00); 15:10 rounds up to 15:30 on the 30-minute grid.
	if p.Appointment.AppointmentId != "appt-1" || p.Appointment.DoorCode != "D1" || p.Appointment.Version != 4 {
		t.Fatalf("appointment = %+v", p.Appointment)
	}
	if !p.Slot.WindowStart.Equal(ydAt(15, 30)) || !p.Slot.WindowEnd.Equal(ydAt(16, 30)) {
		t.Fatalf("slot = %+v", p.Slot)
	}
	if len(p.Appointment.Trailers) != 1 {
		t.Errorf("the proposal names the trailers involved: %+v", p.Appointment.Trailers)
	}
	if p.NextCheck == "" || len(p.Evidence) != 2 || p.ReasonCodes[0] != policy.ReasonAppointmentAtRiskLateETA {
		t.Errorf("proposal = %+v", p)
	}
	if len(dock.availCalls) != 1 || dock.availCalls[0] != "D1" || dock.minutesSeen[0] != 60 {
		t.Errorf("availability reads = %v minutes %v, want one read of D1 for the appointment's own 60 minutes", dock.availCalls, dock.minutesSeen)
	}
}

func TestRescheduleOutlookAppointmentFilterAndErrors(t *testing.T) {
	ctx := context.Background()
	o := newOutlook2(t, dockWithTwoAtRisk(), nil)
	got, err := o.Execute(ctx, usecases.RescheduleInput{SiteId: "WH1", AppointmentId: "appt-2"})
	// appt-2 has no ETA; its own 14:00 window is the one it already has, so the next on the 30-minute grid.
	if err != nil || got.Proposal.Appointment.AppointmentId != "appt-2" || !got.Proposal.Slot.WindowStart.Equal(ydAt(14, 30)) {
		t.Fatalf("named appointment: %+v err=%v", got.Proposal, err)
	}
	if _, err := o.Execute(ctx, usecases.RescheduleInput{SiteId: "WH1", AppointmentId: "appt-9"}); !errors.Is(err, usecases.ErrAppointmentNotAtRisk) {
		t.Errorf("unknown appointment err = %v", err)
	}
	if _, err := o.Execute(ctx, usecases.RescheduleInput{SiteId: ""}); !errors.Is(err, usecases.ErrInvalidInput) {
		t.Errorf("blank site err = %v", err)
	}
	if _, err := o.Execute(ctx, usecases.RescheduleInput{SiteId: "WH1", AppointmentId: " x"}); !errors.Is(err, usecases.ErrInvalidInput) {
		t.Errorf("padded appointment id err = %v", err)
	}
	empty := newOutlook2(t, &fakeDock{calendar: ports.DockCalendar{}}, nil)
	if _, err := empty.Execute(ctx, usecases.RescheduleInput{SiteId: "WH1"}); !errors.Is(err, usecases.ErrNoAtRiskAppointment) {
		t.Errorf("nothing at risk err = %v", err)
	}
	boom := errors.New("down")
	d := dockWithTwoAtRisk()
	d.atRiskErr = boom
	if _, err := newOutlook2(t, d, nil).Execute(ctx, usecases.RescheduleInput{SiteId: "WH1"}); !errors.Is(err, boom) {
		t.Errorf("at-risk read failure err = %v", err)
	}
	d = dockWithTwoAtRisk()
	d.calendarErr = boom
	if _, err := newOutlook2(t, d, nil).Execute(ctx, usecases.RescheduleInput{SiteId: "WH1"}); !errors.Is(err, boom) {
		t.Errorf("calendar read failure err = %v: the grid is unknown, never guessed", err)
	}
}

func TestRescheduleOutlookSkipsWhatHasNoSlotAndSaysWhy(t *testing.T) {
	dock := dockWithTwoAtRisk()
	dock.availErr = map[string]error{"D1": errors.New("availability down")}
	got, err := newOutlook2(t, dock, nil).Execute(context.Background(), usecases.RescheduleInput{SiteId: "WH1"})
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if got.Proposal.Appointment.AppointmentId != "appt-2" {
		t.Fatalf("the next candidate should be proposed: %+v", got.Proposal)
	}
	if len(got.Skipped) != 1 || got.Skipped[0] != (usecases.SkippedAppointment{AppointmentId: "appt-1", Reason: policy.SkipAvailabilityUnavailable}) {
		t.Errorf("skipped = %+v", got.Skipped)
	}

	dock = dockWithTwoAtRisk()
	dock.free = map[string][]ports.DockSpan{}
	_, err = newOutlook2(t, dock, nil).Execute(context.Background(), usecases.RescheduleInput{SiteId: "WH1"})
	if !errors.Is(err, usecases.ErrNoRescheduleSlot) {
		t.Fatalf("err = %v, want ErrNoRescheduleSlot", err)
	}
}

func TestRescheduleOutlookExaminesAtMostFiveAndReportsTheRest(t *testing.T) {
	dock := &fakeDock{calendar: ports.DockCalendar{Settings: ports.DockCalendarSettings{SlotGranularityMinutes: 30}}, free: map[string][]ports.DockSpan{}}
	var items []ports.DockAppointment
	for i := 0; i < 7; i++ {
		items = append(items, atRiskAppt(fmt.Sprintf("appt-%d", i), "D1", ydAt(13, i), ydAt(14, i), nil, 1))
	}
	dock.pages = []ports.DockAppointmentPage{{Items: items}}
	_, err := newOutlook2(t, dock, nil).Execute(context.Background(), usecases.RescheduleInput{SiteId: "WH1"})
	if !errors.Is(err, usecases.ErrNoRescheduleSlot) {
		t.Fatalf("err = %v", err)
	}
	if len(dock.availCalls) != usecases.MaxRescheduleCandidates {
		t.Errorf("availability reads = %d, want the bound %d", len(dock.availCalls), usecases.MaxRescheduleCandidates)
	}
}

func TestRescheduleOutlookLongAppointmentsOmitTheMinutesArgument(t *testing.T) {
	dock := &fakeDock{
		pages:    []ports.DockAppointmentPage{{Items: []ports.DockAppointment{atRiskAppt("appt-1", "D1", ydAt(13, 0), ydAt(18, 0), nil, 1)}}},
		calendar: ports.DockCalendar{Settings: ports.DockCalendarSettings{SlotGranularityMinutes: 30}},
		free:     map[string][]ports.DockSpan{"D1": {span(ydAt(13, 0), ydAt(23, 0))}},
	}
	if _, err := newOutlook2(t, dock, nil).Execute(context.Background(), usecases.RescheduleInput{SiteId: "WH1"}); err != nil {
		t.Fatal(err)
	}
	if dock.minutesSeen[0] != 0 {
		t.Errorf("minutes = %d, want omitted (0) above get_door_availability's 240 bound", dock.minutesSeen[0])
	}
}

// ---- the act use case ---------------------------------------------------------

type fakeRescheduler struct {
	calls atomic.Int32
	mu    sync.Mutex
	seen  []ports.RescheduleAppointmentRequest
	err   error
}

func (f *fakeRescheduler) RescheduleAppointment(_ context.Context, req ports.RescheduleAppointmentRequest) (ports.RescheduledAppointment, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.seen = append(f.seen, req)
	f.mu.Unlock()
	if f.err != nil {
		return ports.RescheduledAppointment{}, f.err
	}
	return ports.RescheduledAppointment{AppointmentId: req.AppointmentId, DoorCode: req.DoorCode, WindowStart: req.WindowStart, WindowEnd: req.WindowEnd, State: "BOOKED", Version: req.ExpectedVersion + 1}, nil
}

type reschedFixture struct {
	uc    *usecases.AppointmentReschedule
	peer  *fakeRescheduler
	clock *time.Time
}

func newReschedFixture(t *testing.T) *reschedFixture {
	t.Helper()
	now := ydNow
	clock := func() time.Time { return now }
	signer, err := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), 5*time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	b := &usecases.YardDockBrief{Dock: dockWithTwoAtRisk(), Yard: yardWithHeldTrailer(), Now: clock}
	outlook, err := usecases.NewRescheduleOutlook(b, quiet(), clock)
	if err != nil {
		t.Fatal(err)
	}
	f := &reschedFixture{peer: &fakeRescheduler{}, clock: &now}
	f.uc, err = usecases.NewAppointmentReschedule(outlook, signer, f.peer, quiet(), clock)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *reschedFixture) propose(t *testing.T) usecases.RescheduleProposal {
	t.Helper()
	p, err := f.uc.Propose(context.Background(), usecases.RescheduleInput{SiteId: "WH1"})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	return p
}

func TestNewAppointmentRescheduleRequiresEveryCollaborator(t *testing.T) {
	signer, _ := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), time.Minute, nil)
	outlook, _ := usecases.NewRescheduleOutlook(&usecases.YardDockBrief{Dock: &fakeDock{}}, nil, nil)
	peer := &fakeRescheduler{}
	for name, args := range map[string]func() error{
		"no outlook":     func() error { _, e := usecases.NewAppointmentReschedule(nil, signer, peer, nil, nil); return e },
		"no signer":      func() error { _, e := usecases.NewAppointmentReschedule(outlook, nil, peer, nil, nil); return e },
		"no rescheduler": func() error { _, e := usecases.NewAppointmentReschedule(outlook, signer, nil, nil, nil); return e },
	} {
		if args() == nil {
			t.Errorf("%s: want a construction error", name)
		}
	}
	if _, err := usecases.NewAppointmentReschedule(outlook, signer, peer, nil, nil); err != nil {
		t.Errorf("defaults must be accepted: %v", err)
	}
}

func TestRescheduleProposeWritesNothingAndMintsOneBoundToken(t *testing.T) {
	f := newReschedFixture(t)
	p := f.propose(t)
	if f.peer.calls.Load() != 0 {
		t.Fatal("proposing reached the peer")
	}
	if !strings.HasPrefix(p.ProposalId, "ydp-") || p.Token == "" || !p.ExpiresAt.Equal(ydNow.Add(5*time.Minute)) {
		t.Fatalf("proposal = %+v", p)
	}
	if p.ExpectedVersion != 4 || p.Outlook.Proposal.Appointment.AppointmentId != "appt-1" {
		t.Fatalf("proposal binds %+v", p)
	}
}

func TestRescheduleProposeRefusesWhenThereIsNothingToConfirm(t *testing.T) {
	f := newReschedFixture(t)
	if _, err := f.uc.Propose(context.Background(), usecases.RescheduleInput{SiteId: "WH1", AppointmentId: "appt-9"}); !errors.Is(err, usecases.ErrAppointmentNotAtRisk) {
		t.Errorf("err = %v", err)
	}
}

func TestRescheduleApproveDelegatesExactlyTheBoundChangeWithAttributionAndAKeyFromTheProposal(t *testing.T) {
	f := newReschedFixture(t)
	p := f.propose(t)
	out, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1")
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if len(f.peer.seen) != 1 {
		t.Fatalf("peer calls = %d", len(f.peer.seen))
	}
	got := f.peer.seen[0]
	want := ports.RescheduleAppointmentRequest{
		AppointmentId: "appt-1", DoorCode: "D1", WindowStart: ydAt(15, 30), WindowEnd: ydAt(16, 30), ExpectedVersion: 4,
		IdempotencyKey: "reschedule-" + p.ProposalId, ProposalId: p.ProposalId, ApprovedBy: "planner-1", AgentId: "warehouse-ops-agent",
	}
	if got != want {
		t.Fatalf("request = %+v\nwant      %+v", got, want)
	}
	if out.ProposalId != p.ProposalId || out.ApprovedBy != "planner-1" || out.Appointment.Version != 5 || !out.ExecutedAt.Equal(ydNow) {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestRescheduleApproveRefusalsNeverCallThePeer(t *testing.T) {
	f := newReschedFixture(t)
	p := f.propose(t)
	other := f.propose(t)
	ctx := context.Background()
	for name, tc := range map[string]struct {
		id, token, by string
		want          error
	}{
		"no approver":      {p.ProposalId, p.Token, "", usecases.ErrInvalidInput},
		"blank approver":   {p.ProposalId, p.Token, "  ", usecases.ErrInvalidInput},
		"forged token":     {p.ProposalId, p.Token + "x", "planner-1", approval.ErrInvalidToken},
		"empty token":      {p.ProposalId, "", "planner-1", approval.ErrInvalidToken},
		"another proposal": {other.ProposalId, p.Token, "planner-1", usecases.ErrProposalMismatch},
		"a release token":  {p.ProposalId, mustReleaseToken(t), "planner-1", approval.ErrInvalidToken},
	} {
		if _, err := f.uc.Approve(ctx, tc.id, tc.token, tc.by); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
	if f.peer.calls.Load() != 0 {
		t.Fatalf("a refused approval reached the peer %d times", f.peer.calls.Load())
	}
}

func mustReleaseToken(t *testing.T) string {
	t.Helper()
	s, _ := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), 5*time.Minute, func() time.Time { return ydNow })
	tok, _, err := s.Mint(approval.ActionReleaseNextWork, "pick", "deterministic", "r")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestRescheduleApproveExpiredTokenNeverCallsThePeer(t *testing.T) {
	f := newReschedFixture(t)
	p := f.propose(t)
	*f.clock = ydNow.Add(5 * time.Minute)
	if _, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1"); !errors.Is(err, approval.ErrExpired) {
		t.Fatalf("err = %v, want ErrExpired", err)
	}
	if f.peer.calls.Load() != 0 {
		t.Fatal("an expired token reached the peer")
	}
}

func TestRescheduleApproveIsAtMostOnceEvenWhenRacing(t *testing.T) {
	f := newReschedFixture(t)
	p := f.propose(t)
	var wg sync.WaitGroup
	var won, used atomic.Int32
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1")
			switch {
			case err == nil:
				won.Add(1)
			case errors.Is(err, usecases.ErrTokenAlreadyUsed):
				used.Add(1)
			default:
				t.Errorf("unexpected err %v", err)
			}
		}()
	}
	wg.Wait()
	if won.Load() != 1 || used.Load() != 7 || f.peer.calls.Load() != 1 {
		t.Fatalf("won=%d used=%d peer calls=%d, want 1/7/1", won.Load(), used.Load(), f.peer.calls.Load())
	}
}

func TestReschedulePeerFailureConsumesTheTokenAndSurfacesTheTypedError(t *testing.T) {
	f := newReschedFixture(t)
	f.peer.err = fmt.Errorf("%w: down", ports.ErrDockAgentUnreachable)
	p := f.propose(t)
	if _, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1"); !errors.Is(err, ports.ErrDockAgentUnreachable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1"); !errors.Is(err, usecases.ErrTokenAlreadyUsed) {
		t.Fatalf("a failed delegation must not be retried by replaying the token: %v", err)
	}
	if f.peer.calls.Load() != 1 {
		t.Fatalf("peer calls = %d", f.peer.calls.Load())
	}
}

func TestRescheduleUsedNonceSetIsPrunedOnceTokensExpire(t *testing.T) {
	f := newReschedFixture(t)
	for i := 0; i < 3; i++ {
		p := f.propose(t)
		if _, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1"); err != nil {
			t.Fatal(err)
		}
	}
	*f.clock = ydNow.Add(time.Hour)
	p := f.propose(t)
	if _, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "planner-1"); err != nil {
		t.Fatalf("a fresh approval after the old tokens expired: %v", err)
	}
}

func TestRescheduleIdempotencyKeyDerivesFromTheProposalAlone(t *testing.T) {
	if got := usecases.RescheduleIdempotencyKey("ydp-abc"); got != "reschedule-ydp-abc" {
		t.Fatalf("key = %q", got)
	}
	if n := len(usecases.RescheduleIdempotencyKey("ydp-" + strings.Repeat("a", 32))); n > 128 {
		t.Fatalf("key length %d exceeds the peer's 128", n)
	}
}

func TestYardDockBriefDefaultsToTheWallClock(t *testing.T) {
	before := time.Now()
	got, err := (&usecases.YardDockBrief{Dock: dockWithTwoAtRisk()}).Execute(context.Background(), "WH1")
	if err != nil || got.GeneratedAt.Before(before) {
		t.Fatalf("generatedAt = %v err = %v", got.GeneratedAt, err)
	}
}

func TestRescheduleOutlookStillProposesWhenTheYardBoardIsDown(t *testing.T) {
	yard := yardWithHeldTrailer()
	yard.boardErr = errors.New("down")
	got, err := newOutlook2(t, dockWithTwoAtRisk(), yard).Execute(context.Background(), usecases.RescheduleInput{SiteId: "WH1"})
	if err != nil || got.Proposal.Appointment.AppointmentId != "appt-1" || len(got.Proposal.Appointment.Trailers) != 0 {
		t.Fatalf("proposal = %+v err = %v: the trailers are decoration, not a precondition", got.Proposal, err)
	}
}

func TestRescheduleProposeFailsWhenTheTokenCannotBeBound(t *testing.T) {
	f := newReschedFixture(t)
	bad := &stubOutlook{res: usecases.RescheduleOutlookResult{Proposal: usecases.ProposedReschedule{Appointment: policy.AtRiskItem{AppointmentId: "", DoorCode: "D1"}}}}
	signer, _ := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), time.Minute, nil)
	uc, err := usecases.NewAppointmentReschedule(bad, signer, f.peer, quiet(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := uc.Propose(context.Background(), usecases.RescheduleInput{SiteId: "WH1"}); !errors.Is(err, approval.ErrInvalidToken) {
		t.Fatalf("err = %v, want a refusal to mint an unbound token", err)
	}
	failing := &stubOutlook{err: errors.New("x")}
	uc, _ = usecases.NewAppointmentReschedule(failing, signer, f.peer, quiet(), nil)
	if _, err := uc.Propose(context.Background(), usecases.RescheduleInput{SiteId: "WH1"}); err == nil {
		t.Fatal("an outlook failure must surface")
	}
}

type stubOutlook struct {
	res usecases.RescheduleOutlookResult
	err error
}

func (s *stubOutlook) Execute(context.Context, usecases.RescheduleInput) (usecases.RescheduleOutlookResult, error) {
	return s.res, s.err
}
