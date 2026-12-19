package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// fuzzPeer is a stub peer agent (the real SDK server side) that answers every skill call with the envelope the
// fuzz iteration sets. One peer serves a whole fuzz run, so the iteration does not open a listener.
type fuzzPeer struct {
	*httptest.Server
	mu  sync.Mutex
	env any
}

func (p *fuzzPeer) set(env any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.env = env
}

func (p *fuzzPeer) answer() any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.env
}

func newFuzzPeer(tb testing.TB) *fuzzPeer {
	tb.Helper()
	listener, err := netListen()
	if err != nil {
		tb.Fatalf("listen: %v", err)
	}
	peer := &fuzzPeer{}
	executor := a2asrv.AgentExecutorFunc(func(_ context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			yield(a2a.NewMessageForTask(a2a.MessageRoleAgent, ec, a2a.NewDataPart(peer.answer())), nil)
		}
	})
	card := &a2a.AgentCard{
		Name: "fuzz-peer", Description: "test double", Version: "test",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface("http://"+listener.Addr().String()+"/", a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{"application/json"}, DefaultOutputModes: []string{"application/json"},
		Skills: []a2a.AgentSkill{{ID: "any", Name: "any", Description: "test double skill"}},
	}
	mux := http.NewServeMux()
	mux.Handle("/", a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor)))
	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	peer.Server = &httptest.Server{Listener: listener, Config: &http.Server{Handler: mux}}
	peer.Start()
	tb.Cleanup(peer.Close)
	return peer
}

// fuzzEnvelope is the skill-answer envelope for one iteration, or ok=false when the inputs are not a valid
// JSON document (the wire only ever carries valid UTF-8 JSON).
func fuzzEnvelope(data []byte, withProblem bool, status int, typ, title, detail string) (map[string]any, bool) {
	if !utf8.Valid(data) || !json.Valid(data) || !utf8.ValidString(typ) || !utf8.ValidString(title) || !utf8.ValidString(detail) {
		return nil, false
	}
	env := map[string]any{"skill": "s", "data": json.RawMessage(data)}
	if withProblem {
		env["problem"] = map[string]any{"type": typ, "title": title, "detail": detail, "status": status}
	}
	return env, true
}

// sdkDecodable reports whether data survives the A2A SDK's decoding of a data part (encoding/json into
// map[string]any). Valid JSON can still fail it: a number outside the float64 range (1e1000) makes the
// SDK refuse the WHOLE message ("result violates A2A spec"), so the client never sees the envelope or its
// problem and answers the off-contract error, whatever the problem said.
func sdkDecodable(data []byte) bool {
	var v any
	return json.Unmarshal(data, &v) == nil
}

// assertUndecodableAnswer: an answer the SDK cannot decode is off-contract: exactly the port's unreachable
// error and the zero value.
func assertUndecodableAnswer[T comparable](t *testing.T, data []byte, err error, got T, unreachable error) {
	t.Helper()
	var zero T
	if !errors.Is(err, unreachable) || got != zero {
		t.Fatalf("answer %q the SDK cannot decode: err = %v got %+v, want %v", data, err, got, unreachable)
	}
}

func fuzzSeeds(f *testing.F, datas ...string) {
	f.Helper()
	for _, d := range datas {
		f.Add([]byte(d), false, 0, "", "", "")
	}
	for _, status := range []int{400, 404, 409, 412, 422, 500, 0, -1} {
		f.Add([]byte(`{}`), true, status, "https://x/concurrent-update", "title", "detail")
	}
	// valid JSON the SDK cannot decode (out of the float64 range): off-contract whatever the problem says
	f.Add([]byte(`{"x":1e1000}`), true, 409, "https://x/concurrent-update", "title", "detail")
}

// wantReleaseProblem is the documented problem-to-error mapping of the work-planning client.
func wantReleaseProblem(status int) error {
	switch status {
	case 404:
		return ports.ErrUnknownWorkPlanningPath
	case 409:
		return ports.ErrNoPendingWork
	}
	return ports.ErrWorkPlanningUnreachable
}

// FuzzReleaseNextWorkAnswer: whatever a peer answers to release_next_work, the client never panics and returns
// either the released unit or exactly one of the port's three typed errors: a problem maps by status (404 unknown
// path, 409 nothing pending, anything else unreachable) and an answer with neither a problem nor a releasedWork
// is off-contract (unreachable), never a zero-value success.
func FuzzReleaseNextWorkAnswer(f *testing.F) {
	peer := newFuzzPeer(f)
	fuzzSeeds(f, `{"releasedWork":{"workUnitId":"wu-1","cpt":"2026-12-24T09:00:00Z","ref":"o-1"}}`, `{}`, `null`, `[]`, `{"releasedWork":null}`, `{"releasedWork":[]}`)
	f.Fuzz(func(t *testing.T, data []byte, withProblem bool, status int, typ, title, detail string) {
		env, ok := fuzzEnvelope(data, withProblem, status, typ, title, detail)
		if !ok {
			return
		}
		peer.set(env)
		// A fresh client per input: the peer circuit breaker opens after three consecutive
		// failures, so a client shared across inputs answers "breaker open" for whatever comes next.
		client := NewClient(peer.URL, nil)
		got, err := client.ReleaseNextWork(context.Background(), "p1")
		switch {
		case !sdkDecodable(data):
			assertUndecodableAnswer(t, data, err, got, ports.ErrWorkPlanningUnreachable)
		case withProblem:
			want := wantReleaseProblem(status)
			if !errors.Is(err, want) || !strings.Contains(err.Error(), detail) || got != (ports.ReleasedWork{}) {
				t.Fatalf("problem %d: err = %v, got = %+v, want %v", status, err, got, want)
			}
		case err != nil:
			if !errors.Is(err, ports.ErrWorkPlanningUnreachable) || got != (ports.ReleasedWork{}) {
				t.Fatalf("off-contract answer %q: err = %v got %+v", data, err, got)
			}
		default:
			var d struct {
				ReleasedWork *struct {
					WorkUnitId string `json:"workUnitId"`
				} `json:"releasedWork"`
			}
			if json.Unmarshal(data, &d) != nil || d.ReleasedWork == nil || got.WorkUnitId != d.ReleasedWork.WorkUnitId {
				t.Fatalf("success %+v without a releasedWork in %q", got, data)
			}
		}
	})
}

// FuzzAssignLaborAnswer: the assign_labor delegation answer maps like the release one (404 not found, 409
// rejected, 400 invalid, anything else unreachable) and success only ever comes from a laborAssigned object.
func FuzzAssignLaborAnswer(f *testing.F) {
	peer := newFuzzPeer(f)
	fuzzSeeds(f, `{"laborAssigned":{"associateId":"a1","pathId":"p2","assignmentId":"as-1"}}`, `{}`, `null`, `{"laborAssigned":null}`)
	f.Fuzz(func(t *testing.T, data []byte, withProblem bool, status int, typ, title, detail string) {
		env, ok := fuzzEnvelope(data, withProblem, status, typ, title, detail)
		if !ok {
			return
		}
		peer.set(env)
		// A fresh client per input: the peer circuit breaker opens after three consecutive
		// failures, so a client shared across inputs answers "breaker open" for whatever comes next.
		client := NewLaborClient(peer.URL, nil)
		got, err := client.AssignLabor(context.Background(), ports.AssignLaborRequest{AssociateId: "a1", PathId: "p2", ProposalId: "lrp-1", ApprovedBy: "h", AgentId: "ag"})
		switch {
		case !sdkDecodable(data):
			assertUndecodableAnswer(t, data, err, got, ports.ErrWorkforceAgentUnreachable)
		case withProblem:
			want := ports.ErrWorkforceAgentUnreachable
			switch status {
			case 404:
				want = ports.ErrAssignmentNotFound
			case 409:
				want = ports.ErrAssignmentRejected
			case 400:
				want = ports.ErrAssignmentInvalid
			}
			if !errors.Is(err, want) || got != (ports.LaborAssignment{}) {
				t.Fatalf("problem %d: err = %v, got = %+v, want %v", status, err, got, want)
			}
		case err != nil:
			if !errors.Is(err, ports.ErrWorkforceAgentUnreachable) || got != (ports.LaborAssignment{}) {
				t.Fatalf("off-contract answer %q: err = %v got %+v", data, err, got)
			}
		default:
			var d struct {
				LaborAssigned *struct{} `json:"laborAssigned"`
			}
			if json.Unmarshal(data, &d) != nil || d.LaborAssigned == nil {
				t.Fatalf("success %+v without a laborAssigned in %q", got, data)
			}
		}
	})
}

var rescheduleTypedErrors = []error{ports.ErrAppointmentNotFound, ports.ErrAppointmentChanged, ports.ErrRescheduleRejected, ports.ErrRescheduleInvalid, ports.ErrDockAgentUnreachable}

// wantRescheduleProblem is the documented problem-to-error mapping of the dock-scheduling client.
func wantRescheduleProblem(status int, typ string) error {
	switch {
	case status == 404:
		return ports.ErrAppointmentNotFound
	case status == 412 || (status == 409 && strings.HasSuffix(typ, "/concurrent-update")):
		return ports.ErrAppointmentChanged
	case status == 409 || status == 422:
		return ports.ErrRescheduleRejected
	case status == 400:
		return ports.ErrRescheduleInvalid
	}
	return ports.ErrDockAgentUnreachable
}

func isRescheduleTyped(err error) bool {
	for _, e := range rescheduleTypedErrors {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// assertRescheduleAccepted: an accepted answer is the reschedule of THIS appointment attributed to THIS
// proposal and approver.
func assertRescheduleAccepted(t *testing.T, req ports.RescheduleAppointmentRequest, data []byte, got ports.RescheduledAppointment) {
	t.Helper()
	var d struct {
		AppointmentChange struct {
			Operation   string `json:"operation"`
			Appointment struct {
				AppointmentId string `json:"appointmentId"`
			} `json:"appointment"`
			InitiatedBy struct {
				ProposalId string `json:"proposalId"`
				ApprovedBy string `json:"approvedBy"`
			} `json:"initiatedBy"`
		} `json:"appointmentChange"`
	}
	c := &d.AppointmentChange
	if json.Unmarshal(data, &d) != nil || c.Operation != "reschedule" || c.Appointment.AppointmentId != req.AppointmentId ||
		c.InitiatedBy.ProposalId != req.ProposalId || c.InitiatedBy.ApprovedBy != req.ApprovedBy || got.AppointmentId != req.AppointmentId {
		t.Fatalf("accepted an answer that is not this reschedule of this proposal: %q -> %+v", data, got)
	}
}

// FuzzRescheduleAnswer: the dock-scheduling answer is accepted only when it is the reschedule of THIS
// appointment, attributed to THIS proposal and approver (a write guard: an answer that does not echo the
// attribution is off-contract, "unknown whether it moved"); problems map by status and type; every refusal is
// one of the port's five typed errors.
func FuzzRescheduleAnswer(f *testing.F) {
	peer := newFuzzPeer(f)
	const ok = `{"appointmentChange":{"operation":"reschedule","appointment":{"appointmentId":"ap-1","doorCode":"D1","windowStart":"2026-12-05T13:00:00Z","windowEnd":"2026-12-05T14:00:00Z","state":"BOOKED","version":4},"initiatedBy":{"via":"agent","proposalId":"ydp-1","approvedBy":"human","agentId":"ag"},"replayed":false}}`
	fuzzSeeds(f, ok, `{}`, `null`, strings.Replace(ok, `"ydp-1"`, `"other"`, 1), strings.Replace(ok, `"reschedule"`, `"book"`, 1), strings.Replace(ok, `"ap-1"`, `"ap-2"`, 1))
	req := ports.RescheduleAppointmentRequest{
		AppointmentId: "ap-1", DoorCode: "D1", WindowStart: time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC), WindowEnd: time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC),
		ExpectedVersion: 3, IdempotencyKey: "k", ProposalId: "ydp-1", ApprovedBy: "human", AgentId: "ag",
	}
	f.Fuzz(func(t *testing.T, data []byte, withProblem bool, status int, typ, title, detail string) {
		env, valid := fuzzEnvelope(data, withProblem, status, typ, title, detail)
		if !valid {
			return
		}
		peer.set(env)
		// A fresh client per input: the peer circuit breaker opens after three consecutive
		// failures, so a client shared across inputs answers "breaker open" for whatever comes next.
		client := NewDockClient(peer.URL, nil)
		got, err := client.RescheduleAppointment(context.Background(), req)
		switch {
		case !sdkDecodable(data):
			assertUndecodableAnswer(t, data, err, got, ports.ErrDockAgentUnreachable)
		case err != nil:
			if got != (ports.RescheduledAppointment{}) || !isRescheduleTyped(err) {
				t.Fatalf("error %v with value %+v is not one of the port's typed errors", err, got)
			}
			if want := wantRescheduleProblem(status, typ); withProblem && !errors.Is(err, want) {
				t.Fatalf("problem %d %q: err = %v, want %v", status, typ, err, want)
			}
		case withProblem:
			t.Fatalf("a problem answer %d produced a success %+v", status, got)
		default:
			assertRescheduleAccepted(t, req, data, got)
		}
	})
}

// assertSummary: a summary's count covers the cases listed, at most MaxExceptionCases of them, each with an id,
// escalated cases first.
func assertSummary(t *testing.T, got ports.ExceptionSummary) {
	t.Helper()
	if got.OpenCount < 0 || len(got.Cases) > ports.MaxExceptionCases || len(got.Cases) > got.OpenCount {
		t.Fatalf("summary %+v is inconsistent", got)
	}
	seenPlain := false
	for _, c := range got.Cases {
		if c.CaseID == "" || (c.Escalated && seenPlain) {
			t.Fatalf("case %+v out of order or without an id in %+v", c, got)
		}
		seenPlain = seenPlain || !c.Escalated
	}
}

// FuzzOpenExceptionsAnswer: the advisory exception lookup never panics; it answers an ExceptionSummary or a
// wrapped ErrExceptionContextUnavailable, never both, and a summary is always consistent (see assertSummary).
func FuzzOpenExceptionsAnswer(f *testing.F) {
	peer := newFuzzPeer(f)
	fuzzSeeds(f, `{"exceptions":{"count":1,"cases":[{"caseId":"c1","sourceType":"a.b.C","status":"OPEN","severity":"HIGH","queue":"q","escalated":true}]}}`,
		`{"exceptions":{"count":0,"cases":[]}}`, `{"exceptions":{"count":2,"cases":[{"caseId":"c1"}]}}`, `{"exceptions":{"count":1,"cases":[{"caseId":""}]}}`,
		`{"exceptions":{"count":-1,"cases":[]}}`, `{"exceptions":null}`, `{}`, `[]`)
	f.Fuzz(func(t *testing.T, data []byte, withProblem bool, status int, typ, title, detail string) {
		env, ok := fuzzEnvelope(data, withProblem, status, typ, title, detail)
		if !ok {
			return
		}
		peer.set(env)
		// A fresh client per input: the peer circuit breaker opens after three consecutive
		// failures, so a client shared across inputs answers "breaker open" for whatever comes next.
		client := NewExceptionClient(peer.URL, nil)
		got, err := client.OpenExceptions(context.Background(), ports.ExceptionContextQuery{})
		switch {
		case err != nil:
			if !errors.Is(err, ports.ErrExceptionContextUnavailable) || got.OpenCount != 0 || len(got.Cases) != 0 {
				t.Fatalf("error %v with %+v", err, got)
			}
		case withProblem:
			t.Fatalf("a problem answer produced a summary %+v", got)
		default:
			assertSummary(t, got)
		}
	})
}
