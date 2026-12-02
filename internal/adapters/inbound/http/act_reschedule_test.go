package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	inboundhttp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/http"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

var ydT0 = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func ydAt(h, m int) time.Time { return time.Date(2026, 12, 2, h, m, 0, 0, time.UTC) }
func ydStr(s string) *string  { return &s }

// ydDock answers only the reads the yard-dock use cases make.
type ydDock struct {
	ports.DockSchedulingClient
	atRisk   []ports.DockAppointment
	err      error
	freeErr  error
	free     []ports.DockSpan
	calendar ports.DockCalendar
}

func (d *ydDock) ListAtRiskAppointments(context.Context, string, int, string) (ports.DockAppointmentPage, error) {
	return ports.DockAppointmentPage{Items: d.atRisk}, d.err
}

func (d *ydDock) GetDockCalendar(context.Context, string) (ports.DockCalendar, error) {
	return d.calendar, nil
}

func (d *ydDock) GetDoorAvailability(context.Context, string, time.Time, time.Time, int) (ports.DockDoorAvailability, error) {
	return ports.DockDoorAvailability{FreeWindows: d.free}, d.freeErr
}

type ydYard struct {
	ports.YardManagementClient
	board  ports.YardBoard
	policy ports.YardPolicy
	moves  []ports.YardMove
}

func (y *ydYard) GetYardBoard(context.Context, string) (ports.YardBoard, error) { return y.board, nil }
func (y *ydYard) GetYardPolicy(context.Context, string) (ports.YardPolicy, error) {
	return y.policy, nil
}

func (y *ydYard) GetYardDwellReport(context.Context, time.Time, time.Time, string) (ports.YardDwellReport, error) {
	return ports.YardDwellReport{}, nil
}

func (y *ydYard) ListMoves(_ context.Context, q ports.YardMoveQuery) (ports.YardMovePage, error) {
	if q.State != "REQUESTED" {
		return ports.YardMovePage{}, nil
	}
	return ports.YardMovePage{Items: y.moves}, nil
}

type ydRescheduler struct {
	calls atomic.Int32
	last  ports.RescheduleAppointmentRequest
	err   error
}

func (r *ydRescheduler) RescheduleAppointment(_ context.Context, req ports.RescheduleAppointmentRequest) (ports.RescheduledAppointment, error) {
	r.calls.Add(1)
	r.last = req
	if r.err != nil {
		return ports.RescheduledAppointment{}, r.err
	}
	return ports.RescheduledAppointment{AppointmentId: req.AppointmentId, DoorCode: req.DoorCode, WindowStart: req.WindowStart, WindowEnd: req.WindowEnd, State: "BOOKED", Version: req.ExpectedVersion + 1}, nil
}

func ydDockFixture() *ydDock {
	eta := ydAt(15, 10)
	return &ydDock{
		atRisk: []ports.DockAppointment{{
			AppointmentID: "appt-1", SiteID: "WH1", DoorCode: "D1", State: "BOOKED", AtRisk: true, AtRiskCause: ydStr("LATE_ETA"), Version: 4,
			WindowStart: ydAt(13, 0), WindowEnd: ydAt(14, 0), Direction: "INBOUND", ETA: &ports.DockETA{ETAAt: eta},
		}},
		calendar: ports.DockCalendar{Settings: ports.DockCalendarSettings{SlotGranularityMinutes: 30}},
		free:     []ports.DockSpan{{Start: ydAt(13, 0), End: ydAt(20, 0)}},
	}
}

type ydRig struct {
	router http.Handler
	dock   *ydDock
	peer   *ydRescheduler
	now    *time.Time
}

func newYdRig(t *testing.T) *ydRig {
	t.Helper()
	now := ydT0
	clock := func() time.Time { return now }
	signer, err := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), 5*time.Minute, clock)
	if err != nil {
		t.Fatal(err)
	}
	dock := ydDockFixture()
	brief := &usecases.YardDockBrief{Dock: dock, Now: clock}
	outlook, err := usecases.NewRescheduleOutlook(brief, nil, clock)
	if err != nil {
		t.Fatal(err)
	}
	peer := &ydRescheduler{}
	uc, err := usecases.NewAppointmentReschedule(outlook, signer, peer, nil, clock)
	if err != nil {
		t.Fatal(err)
	}
	h := &inboundhttp.Handlers{DailyBrief: newTestDailyBrief(), AppointmentReschedule: uc, YardDockBrief: brief, Idempotency: newIdempotencyStore(t)}
	return &ydRig{router: inboundhttp.NewRouter(h, "warehouse-ops-agent-test"), dock: dock, peer: peer, now: &now}
}

const (
	ydProposePath = "/yard-dock/reschedule/proposals"
	ydPropose     = `{"siteId":"WH1"}`
)

func ydApprovePath(id string) string { return ydProposePath + "/" + id + "/approvals" }

func (r *ydRig) postKeyed(path, contentType, key, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	r.router.ServeHTTP(rec, req)
	return rec
}

func (r *ydRig) postJSON(path, body string) *httptest.ResponseRecorder {
	return r.postKeyed(path, "application/json", freshKey(), body)
}

type ydProposalBody struct {
	ProposalId  string `json:"proposalId"`
	Token       string `json:"token"`
	ExpiresAt   string `json:"expiresAt"`
	SiteId      string `json:"siteId"`
	Appointment struct {
		AppointmentId string `json:"appointmentId"`
		DoorCode      string `json:"doorCode"`
		Version       int    `json:"version"`
		WindowStart   string `json:"windowStart"`
		WindowEnd     string `json:"windowEnd"`
		AtRiskCause   string `json:"atRiskCause"`
	} `json:"appointment"`
	ProposedSlot struct {
		DoorCode    string `json:"doorCode"`
		WindowStart string `json:"windowStart"`
		WindowEnd   string `json:"windowEnd"`
	} `json:"proposedSlot"`
	ReasonCodes []string         `json:"reasonCodes"`
	Evidence    []map[string]any `json:"evidence"`
	NextCheck   string           `json:"nextCheck"`
	Skipped     []map[string]any `json:"skipped"`
}

func ydProposeOK(t *testing.T, r *ydRig) ydProposalBody {
	t.Helper()
	rec := r.postJSON(ydProposePath, ydPropose)
	if rec.Code != http.StatusOK {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	var out ydProposalBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func ydApproveBody(p ydProposalBody) string {
	return fmt.Sprintf(`{"token":%q,"approvedBy":"planner-1"}`, p.Token)
}

func TestRescheduleRoutes503WhenNotConfigured(t *testing.T) {
	router := inboundhttp.NewRouter(&inboundhttp.Handlers{DailyBrief: newTestDailyBrief(), Idempotency: newIdempotencyStore(t)}, "t")
	for _, p := range []string{ydProposePath, ydApprovePath("ydp-x")} {
		req := httptest.NewRequest(http.MethodPost, p, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", freshKey())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "DOCK_SCHEDULING_A2A_URL") {
			t.Errorf("%s = %d %s, want 503 naming the env var", p, rec.Code, rec.Body)
		}
	}
}

func TestReschedulePropose_ReturnsOneChangeWithATokenAndWritesNothing(t *testing.T) {
	rig := newYdRig(t)
	out := ydProposeOK(t, rig)
	if !strings.HasPrefix(out.ProposalId, "ydp-") || out.Token == "" || out.ExpiresAt != "2026-12-02T12:05:00Z" || out.SiteId != "WH1" {
		t.Fatalf("proposal = %+v", out)
	}
	if len(out.ReasonCodes) != 2 || len(out.Evidence) != 2 || !strings.HasPrefix(out.NextCheck, "Read-only:") || out.Skipped == nil {
		t.Fatalf("reasons/evidence/nextCheck/skipped = %+v", out)
	}
	if rig.peer.calls.Load() != 0 {
		t.Fatal("propose must not write")
	}
}

func TestReschedulePropose_NamesTheAppointmentAndTheNewWindowOnTheSameDoor(t *testing.T) {
	out := ydProposeOK(t, newYdRig(t))
	a := out.Appointment
	got := []string{a.AppointmentId, a.DoorCode, fmt.Sprint(a.Version), a.AtRiskCause, a.WindowStart, a.WindowEnd,
		out.ProposedSlot.DoorCode, out.ProposedSlot.WindowStart, out.ProposedSlot.WindowEnd}
	want := []string{"appt-1", "D1", "4", "LATE_ETA", "2026-12-02T13:00:00Z", "2026-12-02T14:00:00Z",
		"D1", "2026-12-02T15:30:00Z", "2026-12-02T16:30:00Z"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("proposal = %v, want %v", got, want)
	}
}

func TestReschedulePropose_StatusMapping(t *testing.T) {
	cases := map[string]struct {
		mutate func(*ydRig)
		body   string
		want   int
	}{
		"nothing at risk is 409":      {func(r *ydRig) { r.dock.atRisk = nil }, ydPropose, 409},
		"unknown appointment is 409":  {func(*ydRig) {}, `{"siteId":"WH1","appointmentId":"appt-9"}`, 409},
		"no free slot is 409":         {func(r *ydRig) { r.dock.free = nil }, ydPropose, 409},
		"a blank site is 400":         {func(*ydRig) {}, `{"siteId":""}`, 400},
		"an unknown field is 400":     {func(*ydRig) {}, `{"siteId":"WH1","door":"D1"}`, 400},
		"dock-scheduling down is 502": {func(r *ydRig) { r.dock.err = errors.New("down") }, ydPropose, 502},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newYdRig(t)
			tc.mutate(rig)
			rec := rig.postJSON(ydProposePath, tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d %s, want %d", rec.Code, rec.Body, tc.want)
			}
			if strings.Contains(rec.Body.String(), `"token"`) {
				t.Fatalf("a refused proposal leaked a token: %s", rec.Body)
			}
		})
	}
}

func TestRescheduleApprove_AnswersTheOutcome(t *testing.T) {
	rig := newYdRig(t)
	p := ydProposeOK(t, rig)
	rec := rig.postJSON(ydApprovePath(p.ProposalId), ydApproveBody(p))
	if rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	want := map[string]any{
		"proposalId": p.ProposalId, "appointmentId": "appt-1", "doorCode": "D1", "state": "BOOKED", "version": float64(5),
		"approvedBy": "planner-1", "replayed": false, "windowStart": "2026-12-02T15:30:00Z", "windowEnd": "2026-12-02T16:30:00Z",
		"executedAt": "2026-12-02T12:00:00Z",
	}
	for k, v := range want {
		if out[k] != v {
			t.Errorf("outcome[%s] = %v, want %v", k, out[k], v)
		}
	}
}

func TestRescheduleApprove_DelegatesTheBoundChangeWithAttribution(t *testing.T) {
	rig := newYdRig(t)
	p := ydProposeOK(t, rig)
	if rec := rig.postJSON(ydApprovePath(p.ProposalId), ydApproveBody(p)); rec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", rec.Code, rec.Body)
	}
	got := rig.peer.last
	want := ports.RescheduleAppointmentRequest{
		AppointmentId: "appt-1", DoorCode: "D1", WindowStart: ydAt(15, 30), WindowEnd: ydAt(16, 30), ExpectedVersion: 4,
		IdempotencyKey: "reschedule-" + p.ProposalId, ProposalId: p.ProposalId, ApprovedBy: "planner-1", AgentId: "warehouse-ops-agent",
	}
	if got != want {
		t.Fatalf("delegated %+v, want %+v", got, want)
	}
}

func TestRescheduleApprove_StatusMapping(t *testing.T) {
	cases := map[string]struct {
		err  error
		want int
		in   string
	}{
		"a domain rule is 409":          {ports.ErrRescheduleRejected, 409, "rejected the reschedule on a domain rule"},
		"a stale appointment is 409":    {ports.ErrAppointmentChanged, 409, "changed since it was proposed"},
		"an unknown appointment is 404": {ports.ErrAppointmentNotFound, 404, ""},
		"refused arguments are 400":     {ports.ErrRescheduleInvalid, 400, ""},
		"an unreachable agent is 502":   {ports.ErrDockAgentUnreachable, 502, "dock-scheduling"},
		"anything else is 502":          {errors.New("weird"), 502, "dock-scheduling"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rig := newYdRig(t)
			rig.peer.err = fmt.Errorf("%w: the peer's own words", tc.err)
			p := ydProposeOK(t, rig)
			rec := rig.postJSON(ydApprovePath(p.ProposalId), ydApproveBody(p))
			if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.in) {
				t.Fatalf("approve = %d %s, want %d containing %q", rec.Code, rec.Body, tc.want, tc.in)
			}
		})
	}
}

func TestRescheduleApprove_RefusalsNeverReachThePeer(t *testing.T) {
	rig := newYdRig(t)
	p := ydProposeOK(t, rig)
	for name, tc := range map[string]struct {
		id, body string
		want     int
	}{
		"forged token":     {p.ProposalId, fmt.Sprintf(`{"token":%q,"approvedBy":"planner-1"}`, p.Token+"x"), 400},
		"no approver":      {p.ProposalId, fmt.Sprintf(`{"token":%q}`, p.Token), 400},
		"another proposal": {"ydp-00000000000000000000000000000000", ydApproveBody(p), 400},
		"unknown field":    {p.ProposalId, fmt.Sprintf(`{"token":%q,"approvedBy":"planner-1","doorCode":"D9"}`, p.Token), 400},
	} {
		if rec := rig.postJSON(ydApprovePath(tc.id), tc.body); rec.Code != tc.want {
			t.Errorf("%s = %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
	}
	if rig.peer.calls.Load() != 0 {
		t.Fatalf("a refused approval reached the peer %d times", rig.peer.calls.Load())
	}
	*rig.now = rig.now.Add(6 * time.Minute)
	if rec := rig.postJSON(ydApprovePath(p.ProposalId), ydApproveBody(p)); rec.Code != http.StatusGone {
		t.Errorf("expired = %d, want 410", rec.Code)
	}
	if rig.peer.calls.Load() != 0 {
		t.Fatal("an expired token reached the peer")
	}
}

func TestRescheduleApprove_ATokenWorksOnceAndRetriesWithItsKeyDelegateOnce(t *testing.T) {
	rig := newYdRig(t)
	p := ydProposeOK(t, rig)
	body := ydApproveBody(p)
	key := freshKey()
	first := rig.postKeyed(ydApprovePath(p.ProposalId), "application/json", key, body)
	again := rig.postKeyed(ydApprovePath(p.ProposalId), "application/json", key, body)
	if first.Code != 200 || again.Code != 200 || again.Header().Get("Idempotency-Replayed") != "true" || again.Body.String() != first.Body.String() {
		t.Fatalf("first=%d replay=%d replayed=%q", first.Code, again.Code, again.Header().Get("Idempotency-Replayed"))
	}
	if second := rig.postJSON(ydApprovePath(p.ProposalId), body); second.Code != http.StatusConflict {
		t.Fatalf("a spent token under a new key = %d, want 409", second.Code)
	}
	if rig.peer.calls.Load() != 1 {
		t.Fatalf("peer calls = %d, want 1", rig.peer.calls.Load())
	}
}

func TestRescheduleRoutesRequireAnIdempotencyKeyAndJSON(t *testing.T) {
	rig := newYdRig(t)
	if rec := rig.postKeyed(ydProposePath, "application/json", "", ydPropose); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "idempotency-key-required") {
		t.Errorf("no key = %d %s", rec.Code, rec.Body)
	}
	if rec := rig.postKeyed(ydProposePath, "text/plain", freshKey(), ydPropose); rec.Code != http.StatusUnsupportedMediaType {
		t.Errorf("text/plain = %d", rec.Code)
	}
}

// OUTCOME: after the nonce is spent, the peer's refusal is stored and a replay
// adds nothing (ADR 0033).
func TestRescheduleApprovalRefusalAfterTheNonceIsSpentIsAnOutcome(t *testing.T) {
	rig := newYdRig(t)
	rig.peer.err = ports.ErrRescheduleRejected
	p := ydProposeOK(t, rig)
	body := ydApproveBody(p)
	key := freshKey()
	first := rig.postKeyed(ydApprovePath(p.ProposalId), "application/json", key, body)
	if first.Code != http.StatusConflict {
		t.Fatalf("first = %d %s", first.Code, first.Body)
	}
	if second := rig.postJSON(ydApprovePath(p.ProposalId), body); second.Code != 409 || !strings.Contains(second.Body.String(), "confirmation token already used") {
		t.Errorf("new key = %d %s, want token already used", second.Code, second.Body)
	}
	replay := rig.postKeyed(ydApprovePath(p.ProposalId), "application/json", key, body)
	if replay.Code != 409 || replay.Body.String() != first.Body.String() || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Errorf("replay = %d replayed=%q", replay.Code, replay.Header().Get("Idempotency-Replayed"))
	}
	if rig.peer.calls.Load() != 1 {
		t.Errorf("peer calls = %d, want 1", rig.peer.calls.Load())
	}
}

// RETRYABLE: a propose refusal reads live dock state and releases its key.
func TestRescheduleProposalRefusalIsRetryableAndReleasesTheKey(t *testing.T) {
	rig := newYdRig(t)
	rig.dock.atRisk = nil
	key := freshKey()
	if rec := rig.postKeyed(ydProposePath, "application/json", key, ydPropose); rec.Code != http.StatusConflict {
		t.Fatalf("first = %d %s", rec.Code, rec.Body)
	}
	rig.dock.atRisk = ydDockFixture().atRisk
	rec := rig.postKeyed(ydProposePath, "application/json", key, ydPropose)
	if rec.Code != http.StatusOK || rec.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("retry under the released key = %d replayed=%q, want a fresh 200", rec.Code, rec.Header().Get("Idempotency-Replayed"))
	}
}

func TestRescheduleRoutesGiveBrowsersNoWrite(t *testing.T) {
	rig := newYdRig(t)
	req := httptest.NewRequest(http.MethodOptions, ydProposePath, nil)
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Access-Control-Request-Method", "POST")
	rec := httptest.NewRecorder()
	rig.router.ServeHTTP(rec, req)
	if got := rec.Header().Get("Access-Control-Allow-Methods"); strings.Contains(got, "POST") {
		t.Fatalf("a browser preflight for POST is allowed: %q", got)
	}
}
