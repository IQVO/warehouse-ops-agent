package usecases_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The three act slices (ADR 0027 release, ADR 0029 labor reallocation, ADR 0035 appointment
// reschedule) as ONE state machine over one signer and one clock, as cmd/agent wires them.
// The model is a list of the proposals it saw minted (kind, id, expiry, what they bind, used
// or not) and the exact delegation requests each write port must have received. It never
// reads the use cases' nonce sets; it predicts every error, every outcome and every
// delegation itself.

const (
	msRelease = "release"
	msRealloc = "realloc"
	msResched = "resched"
)

var errMsPeer = errors.New("ms: peer refused")

// msProp is the model of one minted proposal.
type msProp struct {
	kind  string
	id    string // "" for release proposals (they carry no id)
	token string
	exp   time.Time
	used  bool
	// what the proposal binds
	path, associate, toPath, appointment, door string
	start, end                                 time.Time
	version                                    int64
	unverifiable                               bool // Observation O2: empty once cut to whole seconds
}

// msAssigner records every assign_labor delegation and answers on demand.
type msAssigner struct {
	mu   sync.Mutex
	reqs []ports.AssignLaborRequest
	err  error
}

func (f *msAssigner) AssignLabor(_ context.Context, req ports.AssignLaborRequest) (ports.LaborAssignment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return ports.LaborAssignment{}, f.err
	}
	return ports.LaborAssignment{AssociateId: req.AssociateId, PathId: req.PathId, AssignmentId: "as-" + req.ProposalId}, nil
}

// msRescheduler records every reschedule delegation and answers on demand.
type msRescheduler struct {
	mu   sync.Mutex
	reqs []ports.RescheduleAppointmentRequest
	err  error
}

func (f *msRescheduler) RescheduleAppointment(_ context.Context, req ports.RescheduleAppointmentRequest) (ports.RescheduledAppointment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, req)
	if f.err != nil {
		return ports.RescheduledAppointment{}, f.err
	}
	return ports.RescheduledAppointment{AppointmentId: req.AppointmentId, DoorCode: req.DoorCode, WindowStart: req.WindowStart, WindowEnd: req.WindowEnd, State: "BOOKED", Version: req.ExpectedVersion + 1}, nil
}

// msReallocOutlook answers whatever outlook the harness set.
type msReallocOutlook struct {
	out usecases.ReallocationOutlook
	err error
}

func (f *msReallocOutlook) Execute(context.Context, usecases.LaborReallocationInput) (usecases.ReallocationOutlook, error) {
	return f.out, f.err
}

// msReschedOutlook answers whatever outlook the harness set.
type msReschedOutlook struct {
	out usecases.RescheduleOutlookResult
	err error
}

func (f *msReschedOutlook) Execute(context.Context, usecases.RescheduleInput) (usecases.RescheduleOutlookResult, error) {
	return f.out, f.err
}

// msHarness drives the three use cases against the model.
type msHarness struct {
	cov   *modelCoverage
	clock time.Time
	ttl   time.Duration

	release *usecases.ReleaseWork
	realloc *usecases.LaborReallocation
	resched *usecases.AppointmentReschedule

	decider    *propDecider
	releaser   *propReleaser
	assigner   *msAssigner
	rescheder  *msRescheduler
	reallocOut *msReallocOutlook
	reschedOut *msReschedOutlook

	props     []*msProp
	ids       map[string]bool
	wantPaths []string
	wantLabor []ports.AssignLaborRequest
	wantDock  []ports.RescheduleAppointmentRequest
}

func newMsHarness(t *rapid.T, cov *modelCoverage) *msHarness {
	h := &msHarness{cov: cov, clock: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC).Add(time.Duration(rapid.Int64Range(0, int64(time.Second)).Draw(t, "subsecond"))),
		ttl: 5 * time.Minute, decider: &propDecider{}, releaser: &propReleaser{}, assigner: &msAssigner{}, rescheder: &msRescheduler{},
		reallocOut: &msReallocOutlook{}, reschedOut: &msReschedOutlook{}, ids: map[string]bool{}}
	clock := func() time.Time { return h.clock }
	signer, err := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), h.ttl, clock)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	if h.release, err = usecases.NewReleaseWork(h.decider, signer, h.releaser, logger, clock); err != nil {
		t.Fatal(err)
	}
	if h.realloc, err = usecases.NewLaborReallocation(h.reallocOut, signer, h.assigner, logger, clock); err != nil {
		t.Fatal(err)
	}
	if h.resched, err = usecases.NewAppointmentReschedule(h.reschedOut, signer, h.rescheder, logger, clock); err != nil {
		t.Fatal(err)
	}
	return h
}

// expiry is the model's reading of the token lifetime: now + TTL in whole seconds.
func (h *msHarness) expiry() time.Time { return h.clock.UTC().Add(h.ttl).Truncate(time.Second) }

// fresh checks that a proposal id is the prefix plus 32 lowercase hex digits and new.
func (h *msHarness) fresh(t *rapid.T, prefix, id string) {
	hex := strings.TrimPrefix(id, prefix)
	if !strings.HasPrefix(id, prefix) || len(hex) != 32 || strings.Trim(hex, "0123456789abcdef") != "" || h.ids[id] {
		t.Fatalf("proposal id %q is not a fresh %s<32 hex>", id, prefix)
	}
	h.ids[id] = true
}

// expectErr fails unless err is want (nil means success).
func expectErr(t *rapid.T, what string, err, want error) {
	switch {
	case want != nil && !errors.Is(err, want):
		t.Fatalf("%s: want %v, got %v", what, want, err)
	case want == nil && err != nil:
		t.Fatalf("%s: want success, got %v", what, err)
	}
}

func (h *msHarness) proposeRelease(t *rapid.T) {
	action := rapid.SampledFrom([]policy.RecommendedAction{policy.ActionReleaseNextWork, policy.ActionReleaseNextWork, policy.ActionAssignLabor, policy.FlowBalanceActionHold}).Draw(t, "action")
	partial := rapid.IntRange(0, 3).Draw(t, "partial") == 0
	h.decider.d = policy.Decision{RecommendedAction: action, Partial: partial, MissingSignals: []string{"workforce-management"}, Rationale: "why", Source: policy.SourceDeterministic}
	h.decider.err = nil
	if rapid.IntRange(0, 7).Draw(t, "upstreamDown") == 0 {
		h.decider.err = errMsPeer
	}
	path := rapid.SampledFrom([]string{"pick-a", "pick-b", "pack"}).Draw(t, "path")
	var want error
	switch {
	case h.decider.err != nil:
		want = errMsPeer
		h.cov.reach("release: upstream error")
	case action != policy.ActionReleaseNextWork:
		want = usecases.ErrNotRecommended
		h.cov.reach("release: not recommended")
	case partial:
		want = usecases.ErrIncompleteEvidence
		h.cov.reach("release: incomplete evidence")
	}
	p, err := h.release.Propose(context.Background(), "b1", "s1", path)
	expectErr(t, "release propose", err, want)
	if want != nil {
		if p.Token != "" {
			t.Fatalf("a refused release proposal carries a token: %+v", p)
		}
		return
	}
	if p.Token == "" || !p.ExpiresAt.Equal(h.expiry()) || p.Decision.PathId != path || p.ExceptionContext.Status != usecases.ExceptionContextDisabled {
		t.Fatalf("release proposal = %+v, want a token expiring at %v for %s", p, h.expiry(), path)
	}
	h.props = append(h.props, &msProp{kind: msRelease, token: p.Token, exp: h.expiry(), path: path})
	h.cov.reach("release: proposed")
}

func (h *msHarness) proposeRealloc(t *rapid.T) {
	target := policy.PathStaffing{PathId: "pick-b", PlannedHeads: rapid.IntRange(0, 4).Draw(t, "planned"), ActiveHeads: rapid.IntRange(0, 4).Draw(t, "active"), Understaffed: rapid.Bool().Draw(t, "understaffed")}
	associates := rapid.SliceOfNDistinct(rapid.SampledFrom([]string{"a-1", "a-2", "a-3", "a-4"}), 0, 3, func(s string) string { return s }).Draw(t, "associates")
	moves := make([]policy.ReallocationMove, 0, len(associates))
	for i, a := range associates {
		moves = append(moves, policy.ReallocationMove{Rank: i + 1, AssociateId: a, FromPathId: rapid.SampledFrom([]string{"", "pick-a", "pack"}).Draw(t, "from"), ToPathId: "pick-b"})
	}
	skipped := []policy.SkippedCandidate{{AssociateId: "a-9", Reason: "certification"}}
	h.reallocOut.out = usecases.ReallocationOutlook{SiteCode: "S1", ShiftId: "sh-1", Target: target, Result: policy.ReallocationResult{Moves: moves, Skipped: skipped}}
	h.reallocOut.err = nil
	if rapid.IntRange(0, 7).Draw(t, "upstreamDown") == 0 {
		h.reallocOut.err = errMsPeer
	}
	want := h.predictRealloc(target, len(moves))
	out, err := h.realloc.Propose(context.Background(), usecases.LaborReallocationInput{SiteCode: "S1", ShiftId: "sh-1", ToPathId: "pick-b"})
	expectErr(t, "realloc propose", err, want)
	if want != nil {
		if len(out.Proposals) != 0 {
			t.Fatalf("a refused reallocation carries proposals: %+v", out)
		}
		return
	}
	h.checkRealloc(t, out, target, moves, skipped)
}

// predictRealloc is the model's answer to a reallocation proposal with moves moves.
func (h *msHarness) predictRealloc(target policy.PathStaffing, moves int) error {
	switch {
	case h.reallocOut.err != nil:
		h.cov.reach("realloc: upstream error")
		return errMsPeer
	case moves == 0 && (!target.Understaffed || target.ActiveHeads >= target.PlannedHeads):
		h.cov.reach("realloc: not understaffed")
		return usecases.ErrNotUnderstaffed
	case moves == 0:
		h.cov.reach("realloc: no move")
		return usecases.ErrNoReallocationMove
	}
	return nil
}

// checkRealloc checks an accepted reallocation proposal: one fresh proposal per move, in rank
// order, and records them in the model.
func (h *msHarness) checkRealloc(t *rapid.T, out usecases.ReallocationProposals, target policy.PathStaffing, moves []policy.ReallocationMove, skipped []policy.SkippedCandidate) {
	if len(out.Proposals) != len(moves) || out.SiteCode != "S1" || out.ShiftId != "sh-1" || out.Target != target || !reflect.DeepEqual(out.Skipped, skipped) {
		t.Fatalf("reallocation proposals = %+v, want one per move of %+v", out, moves)
	}
	for i, p := range out.Proposals {
		h.fresh(t, approval.ProposalIdPrefix, p.ProposalId)
		if p.Token == "" || !p.ExpiresAt.Equal(h.expiry()) || !reflect.DeepEqual(p.Move, moves[i]) {
			t.Fatalf("proposal %d = %+v, want move %+v expiring at %v", i, p, moves[i], h.expiry())
		}
		h.props = append(h.props, &msProp{kind: msRealloc, id: p.ProposalId, token: p.Token, exp: h.expiry(), associate: moves[i].AssociateId, toPath: moves[i].ToPathId})
	}
	h.cov.reach("realloc: proposed")
}

func (h *msHarness) proposeResched(t *rapid.T) {
	appointment := rapid.SampledFrom([]string{"ap-1", "ap-2"}).Draw(t, "appointment")
	door := rapid.SampledFrom([]string{"D1", "D2"}).Draw(t, "door")
	start := h.clock.Add(time.Duration(rapid.Int64Range(0, int64(10*time.Hour)).Draw(t, "startIn")))
	end := start.Add(rapid.SampledFrom([]time.Duration{30 * time.Minute, 30 * time.Minute, time.Hour, 0, -time.Minute, 500 * time.Millisecond}).Draw(t, "length"))
	version := rapid.SampledFrom([]int{0, 3, 3, -1}).Draw(t, "version")
	h.reschedOut.out = usecases.RescheduleOutlookResult{SiteId: "S1", Proposal: usecases.ProposedReschedule{
		Appointment: policy.AtRiskItem{AppointmentId: appointment, DoorCode: door, Version: version},
		Slot:        policy.SlotChoice{WindowStart: start, WindowEnd: end},
	}}
	h.reschedOut.err = nil
	if rapid.IntRange(0, 7).Draw(t, "upstreamDown") == 0 {
		h.reschedOut.err = errMsPeer
	}
	var want error
	switch {
	case h.reschedOut.err != nil:
		want = errMsPeer
		h.cov.reach("resched: upstream error")
	case !end.After(start) || version < 0:
		want = approval.ErrInvalidToken
		h.cov.reach("resched: unbindable proposal")
	}
	out, err := h.resched.Propose(context.Background(), usecases.RescheduleInput{SiteId: "S1"})
	expectErr(t, "resched propose", err, want)
	if want != nil {
		if out.Token != "" || out.ProposalId != "" {
			t.Fatalf("a refused reschedule carries a token: %+v", out)
		}
		return
	}
	from, to := start.UTC().Truncate(time.Second), end.UTC().Truncate(time.Second)
	h.fresh(t, approval.RescheduleProposalIdPrefix, out.ProposalId)
	slot := out.Outlook.Proposal.Slot
	if out.Token == "" || !out.ExpiresAt.Equal(h.expiry()) || out.ExpectedVersion != int64(version) || !slot.WindowStart.Equal(from) || !slot.WindowEnd.Equal(to) ||
		out.Outlook.Proposal.Appointment.AppointmentId != appointment {
		t.Fatalf("reschedule proposal = %+v, want %s on %s %v-%v v%d expiring at %v", out, appointment, door, from, to, version, h.expiry())
	}
	h.props = append(h.props, &msProp{kind: msResched, id: out.ProposalId, token: out.Token, exp: h.expiry(), appointment: appointment, door: door,
		start: from, end: to, version: int64(version), unverifiable: !to.After(from)})
	h.cov.reach("resched: proposed")
}

// pick draws a token to present at an approval of kind: mostly one of that slice's own
// proposals, else one of any slice, or garbage.
func (h *msHarness) pick(t *rapid.T, kind string) (*msProp, string) {
	if len(h.props) == 0 || rapid.IntRange(0, 9).Draw(t, "garbage") == 0 {
		return nil, rapid.SampledFrom([]string{"", "not-a-token", "a.b"}).Draw(t, "junk")
	}
	var own []*msProp
	for _, p := range h.props {
		if p.kind == kind {
			own = append(own, p)
		}
	}
	if len(own) > 0 && rapid.IntRange(0, 3).Draw(t, "foreign") != 0 {
		p := own[rapid.IntRange(0, len(own)-1).Draw(t, "own")]
		return p, p.token
	}
	p := h.props[rapid.IntRange(0, len(h.props)-1).Draw(t, "proposal")]
	return p, p.token
}

// verdict is the model's answer to presenting p (nil = garbage) at an approval of kind with
// the given proposal id (ignored for release) and approver.
func (h *msHarness) verdict(kind string, p *msProp, id, approver string) (string, error) {
	switch {
	case kind != msRelease && (strings.TrimSpace(approver) == "" || approver != strings.TrimSpace(approver)):
		return "bad approver", usecases.ErrInvalidInput
	case p == nil || p.kind != kind || p.unverifiable:
		return "foreign token", approval.ErrInvalidToken
	case !h.clock.Before(p.exp):
		return "expired", approval.ErrExpired
	case kind != msRelease && id != p.id:
		return "proposal mismatch", usecases.ErrProposalMismatch
	case p.used:
		return "replay refused", usecases.ErrTokenAlreadyUsed
	}
	return "", nil
}

// failNext draws whether the next delegation fails (it still consumes the token).
func failNext(t *rapid.T) error {
	if rapid.IntRange(0, 4).Draw(t, "peerFails") == 0 {
		return errMsPeer
	}
	return nil
}

func (h *msHarness) approveRelease(t *rapid.T) {
	p, token := h.pick(t, msRelease)
	h.releaser.mu.Lock()
	h.releaser.err = failNext(t)
	failing := h.releaser.err
	h.releaser.mu.Unlock()
	state, want := h.verdict(msRelease, p, "", "")
	if want == nil {
		p.used = true
		h.wantPaths = append(h.wantPaths, p.path)
		state, want = "executed", failing
		if failing != nil {
			state = "delegation failed"
		}
	}
	out, err := h.release.Approve(context.Background(), token)
	expectErr(t, "release approve", err, want)
	if want == nil && (out.PathId != p.path || out.Released.WorkUnitId != "wu-"+p.path || !out.ExecutedAt.Equal(h.clock.UTC())) {
		t.Fatalf("release outcome = %+v, want the release of %s at %v", out, p.path, h.clock)
	}
	if want != nil && out != (usecases.ReleaseOutcome{}) {
		t.Fatalf("a refused release approval returned %+v", out)
	}
	h.cov.reach("release: " + state)
}

// pickId draws the proposal id an approval names: the token's own, another proposal's, or
// one nobody minted.
func (h *msHarness) pickId(t *rapid.T, p *msProp, prefix string) string {
	switch rapid.IntRange(0, 5).Draw(t, "idChoice") {
	case 0:
		return prefix + "00000000000000000000000000000000"
	case 1:
		if len(h.props) > 0 {
			return h.props[rapid.IntRange(0, len(h.props)-1).Draw(t, "otherId")].id
		}
	}
	if p != nil {
		return p.id
	}
	return prefix + "x"
}

func drawApprover(t *rapid.T) string {
	return rapid.SampledFrom([]string{"sup-1", "sup-1", "sup-2", "", "  ", " sup-1"}).Draw(t, "approvedBy")
}

func (h *msHarness) approveRealloc(t *rapid.T) {
	p, token := h.pick(t, msRealloc)
	id, approver := h.pickId(t, p, approval.ProposalIdPrefix), drawApprover(t)
	h.assigner.mu.Lock()
	h.assigner.err = failNext(t)
	failing := h.assigner.err
	h.assigner.mu.Unlock()
	state, want := h.verdict(msRealloc, p, id, approver)
	if want == nil {
		p.used = true
		h.wantLabor = append(h.wantLabor, ports.AssignLaborRequest{AssociateId: p.associate, PathId: p.toPath, ProposalId: p.id, ApprovedBy: approver, AgentId: "warehouse-ops-agent"})
		state, want = "executed", failing
		if failing != nil {
			state = "delegation failed"
		}
	}
	out, err := h.realloc.Approve(context.Background(), id, token, approver)
	expectErr(t, "realloc approve", err, want)
	if want == nil && out != (usecases.ReallocationOutcome{ProposalId: p.id, AssociateId: p.associate, PathId: p.toPath, AssignmentId: "as-" + p.id, ApprovedBy: approver, ExecutedAt: h.clock.UTC()}) {
		t.Fatalf("reallocation outcome = %+v for proposal %+v", out, p)
	}
	if want != nil && out != (usecases.ReallocationOutcome{}) {
		t.Fatalf("a refused reallocation approval returned %+v", out)
	}
	h.cov.reach("realloc: " + state)
}

func (h *msHarness) approveResched(t *rapid.T) {
	p, token := h.pick(t, msResched)
	id, approver := h.pickId(t, p, approval.RescheduleProposalIdPrefix), drawApprover(t)
	h.rescheder.mu.Lock()
	h.rescheder.err = failNext(t)
	failing := h.rescheder.err
	h.rescheder.mu.Unlock()
	state, want := h.verdict(msResched, p, id, approver)
	if want == nil {
		p.used = true
		h.wantDock = append(h.wantDock, ports.RescheduleAppointmentRequest{AppointmentId: p.appointment, DoorCode: p.door, WindowStart: p.start, WindowEnd: p.end,
			ExpectedVersion: p.version, IdempotencyKey: "reschedule-" + p.id, ProposalId: p.id, ApprovedBy: approver, AgentId: "warehouse-ops-agent"})
		state, want = "executed", failing
		if failing != nil {
			state = "delegation failed"
		}
	}
	out, err := h.resched.Approve(context.Background(), id, token, approver)
	expectErr(t, "resched approve", err, want)
	if want == nil && (out.ProposalId != p.id || out.ApprovedBy != approver || !out.ExecutedAt.Equal(h.clock.UTC()) || out.Appointment.AppointmentId != p.appointment ||
		out.Appointment.Version != p.version+1 || !out.Appointment.WindowStart.Equal(p.start) || !out.Appointment.WindowEnd.Equal(p.end)) {
		t.Fatalf("reschedule outcome = %+v for proposal %+v", out, p)
	}
	if want != nil && !reflect.DeepEqual(out, usecases.RescheduleOutcome{}) {
		t.Fatalf("a refused reschedule approval returned %+v", out)
	}
	h.cov.reach("resched: " + state)
}

// advance moves the clock a little, or (one in four) past the token lifetime, so expiry is
// reached at rapid's default step count.
func (h *msHarness) advance(t *rapid.T) {
	if rapid.IntRange(0, 3).Draw(t, "pastTTL") == 0 {
		h.clock = h.clock.Add(h.ttl + time.Duration(rapid.Int64Range(0, int64(time.Second)).Draw(t, "slack")))
		return
	}
	h.clock = h.clock.Add(time.Duration(rapid.Int64Range(1, int64(90*time.Second)).Draw(t, "by")))
}

// dockView makes reschedule requests comparable: instants as Unix nanoseconds.
func dockView(reqs []ports.RescheduleAppointmentRequest) []ports.RescheduleAppointmentRequest {
	out := make([]ports.RescheduleAppointmentRequest, len(reqs))
	for i, r := range reqs {
		r.WindowStart, r.WindowEnd = time.Unix(0, r.WindowStart.UnixNano()).UTC(), time.Unix(0, r.WindowEnd.UnixNano()).UTC()
		out[i] = r
	}
	return out
}

// check: every write port received exactly the delegations the model predicts, in order and
// field for field; proposing never delegated anything.
func (h *msHarness) check(t *rapid.T) {
	h.releaser.mu.Lock()
	paths := append([]string(nil), h.releaser.paths...)
	h.releaser.mu.Unlock()
	if len(paths) != len(h.wantPaths) || (len(paths) > 0 && !reflect.DeepEqual(paths, h.wantPaths)) {
		t.Fatalf("release delegations %v, model %v", paths, h.wantPaths)
	}
	h.assigner.mu.Lock()
	labor := append([]ports.AssignLaborRequest(nil), h.assigner.reqs...)
	h.assigner.mu.Unlock()
	if len(labor) != len(h.wantLabor) || (len(labor) > 0 && !reflect.DeepEqual(labor, h.wantLabor)) {
		t.Fatalf("assign_labor delegations %+v, model %+v", labor, h.wantLabor)
	}
	h.rescheder.mu.Lock()
	dock := dockView(h.rescheder.reqs)
	h.rescheder.mu.Unlock()
	if len(dock) != len(h.wantDock) || (len(dock) > 0 && !reflect.DeepEqual(dock, dockView(h.wantDock))) {
		t.Fatalf("reschedule delegations %+v, model %+v", dock, h.wantDock)
	}
}

func runActSlicesModel(t *rapid.T, cov *modelCoverage) {
	h := newMsHarness(t, cov)
	cov.repeat(t, map[string]func(*rapid.T){
		"proposeRelease": h.proposeRelease, "proposeRealloc": h.proposeRealloc, "proposeResched": h.proposeResched,
		"approveRelease": h.approveRelease, "approveRealloc": h.approveRealloc, "approveResched": h.approveResched,
		"advance": h.advance,
	}, h.check)
}

// TestActSlicesModelProp: random proposals and approvals of all three act slices over one
// signer and one clock keep the use cases equal to their model. A proposal mints exactly when
// the model says (release only on a complete release_next_work recommendation; reallocation
// one token per move, else not-understaffed / no-move; reschedule only for a forward window
// and a non-negative version); an approval is refused with the documented error in the
// documented order (approver, token kind and integrity, expiry, proposal id, replay) and then
// delegates nothing; an accepted approval delegates exactly once, with exactly the bound
// request, even when the peer then fails (at-most-once); a token of one slice is never
// redeemable at another.
func TestActSlicesModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runActSlicesModel(t, nil) })
}

// TestActSlicesModelPropCoverage: at rapid's default 100 checks (pooled over three runs, as
// some outcomes need a proposal, an approval and a second approval of the same slice) the
// generator reaches every outcome of every slice.
func TestActSlicesModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	for range 3 {
		rapid.Check(t, func(t *rapid.T) { runActSlicesModel(t, cov) })
	}
	var states []string
	for _, kind := range []string{msRelease, msRealloc, msResched} {
		for _, s := range []string{"proposed", "upstream error", "foreign token", "expired", "replay refused", "executed", "delegation failed"} {
			states = append(states, kind+": "+s)
		}
	}
	states = append(states, "release: not recommended", "release: incomplete evidence", "realloc: not understaffed", "realloc: no move",
		"resched: unbindable proposal", "realloc: proposal mismatch", "resched: proposal mismatch", "realloc: bad approver", "resched: bad approver")
	cov.require(t, states...)
}
