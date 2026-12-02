package a2a

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/authority"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// dockPeer is an in-memory stand-in for the dock-scheduling A2A agent: the
// REAL SDK server side (self-pointing card, SendMessage over JSON-RPC). Like
// the real skill (internal/adapters/inbound/a2a/write.go on dock-scheduling
// develop) it REJECTS any argument name outside the reschedule operation's
// shape, so a client that sends an unknown name, or one of the book
// operation's, fails here the way it would there. It records every request's
// arguments and the A2A-Version header of every HTTP request.
type dockPeer struct {
	*httptest.Server
	mu       sync.Mutex
	requests []map[string]any
	skills   []string
	versions []string
}

func (p *dockPeer) seen() []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]map[string]any(nil), p.requests...)
}

func (p *dockPeer) versionHeaders() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.versions...)
}

// rescheduleArgNames is the argument set of operation=reschedule: the JSON
// names of dock-scheduling's rescheduleArgs (operation, the attribution
// block, then the business arguments). TestPinnedCardCoversEveryArgument...
// holds it against the pinned copy of the peer's card.
var rescheduleArgNames = map[string]bool{
	"operation": true, "idempotencyKey": true, "proposalId": true, "approvedBy": true, "agentId": true,
	"appointmentId": true, "doorCode": true, "windowStart": true, "windowEnd": true, "expectedVersion": true,
}

func dockProblem(slug, detail string, status int) any {
	return map[string]any{"skill": bookOrRescheduleSkill, "problem": map[string]any{
		"type": "https://errors.dock-scheduling.warehouse-systems.dev/" + slug, "title": "Request refused", "detail": detail, "status": status,
	}}
}

// rescheduled answers like dock-scheduling: the appointment as the use case
// left it (new window, version + 1), the attribution it recorded and replayed.
func rescheduled(args map[string]any) any {
	version, _ := args["expectedVersion"].(float64)
	return map[string]any{"skill": bookOrRescheduleSkill, "data": map[string]any{"appointmentChange": map[string]any{
		"operation": "reschedule",
		"appointment": map[string]any{
			"appointmentId": args["appointmentId"], "doorCode": args["doorCode"], "windowStart": args["windowStart"], "windowEnd": args["windowEnd"],
			"state": "BOOKED", "version": version + 1,
		},
		"initiatedBy": map[string]any{"via": "a2a", "proposalId": args["proposalId"], "approvedBy": args["approvedBy"], "agentId": args["agentId"]},
		"replayed":    false,
	}}}
}

func newDockPeer(t *testing.T, answer func(args map[string]any) any) *dockPeer {
	t.Helper()
	listener, err := netListen()
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	baseURL := "http://" + listener.Addr().String()
	peer := &dockPeer{}
	executor := a2asrv.AgentExecutorFunc(func(_ context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			skill, args := peer.record(ec)
			reply := answer(args)
			for name := range args {
				if !rescheduleArgNames[name] {
					reply = dockProblem("invalid-argument", "unknown argument "+name, 400)
				}
			}
			if skill != bookOrRescheduleSkill {
				reply = dockProblem("unknown-skill", "skill "+skill+" is not offered", 400)
			}
			yield(a2a.NewMessageForTask(a2a.MessageRoleAgent, ec, a2a.NewDataPart(reply)), nil)
		}
	})
	card := &a2a.AgentCard{
		Name: "dock-scheduling-stub", Description: "test double", Version: "test",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(baseURL+"/", a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{"application/json"}, DefaultOutputModes: []string{"application/json"},
		Skills: []a2a.AgentSkill{{ID: bookOrRescheduleSkill, Name: "Book or reschedule", Description: "test double skill"}},
	}
	mux := http.NewServeMux()
	mux.Handle("/", a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor)))
	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	record := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			peer.mu.Lock()
			peer.versions = append(peer.versions, r.Header.Get(a2a.SvcParamVersion))
			peer.mu.Unlock()
		}
		mux.ServeHTTP(w, r)
	})
	peer.Server = &httptest.Server{Listener: listener, Config: &http.Server{Handler: record}}
	peer.Start()
	t.Cleanup(peer.Close)
	return peer
}

func (p *dockPeer) record(ec *a2asrv.ExecutorContext) (string, map[string]any) {
	args, skill := map[string]any{}, ""
	if data, ok := ec.Message.Parts[0].Content.(a2a.Data); ok {
		if m, ok := data.Value.(map[string]any); ok {
			skill, _ = m["skill"].(string)
			if a, ok := m["arguments"].(map[string]any); ok {
				args = a
			}
		}
	}
	p.mu.Lock()
	p.requests = append(p.requests, args)
	p.skills = append(p.skills, skill)
	p.mu.Unlock()
	return skill, args
}

var (
	dockStart = time.Date(2026, 12, 2, 15, 30, 0, 0, time.UTC)
	dockReq   = ports.RescheduleAppointmentRequest{
		AppointmentId: "appt-123e4567-e89b-12d3-a456-426614174000", DoorCode: "WH1-DOCK-IN-01",
		WindowStart: dockStart, WindowEnd: dockStart.Add(time.Hour), ExpectedVersion: 4,
		IdempotencyKey: "reschedule-ydp-abc", ProposalId: "ydp-abc", ApprovedBy: "planner-1", AgentId: "warehouse-ops-agent",
	}
)

func TestRescheduleAppointment_SendsExactlyTheContractArgumentsAndMapsTheAnswer(t *testing.T) {
	peer := newDockPeer(t, rescheduled)
	got, err := NewDockClient(peer.URL+"/", nil).RescheduleAppointment(context.Background(), dockReq)
	if err != nil {
		t.Fatalf("RescheduleAppointment: %v", err)
	}
	want := ports.RescheduledAppointment{AppointmentId: dockReq.AppointmentId, DoorCode: "WH1-DOCK-IN-01", WindowStart: dockStart, WindowEnd: dockStart.Add(time.Hour), State: "BOOKED", Version: 5}
	if got != want {
		t.Fatalf("appointment = %+v, want %+v", got, want)
	}
	wantArgs := map[string]any{
		"operation": "reschedule", "idempotencyKey": "reschedule-ydp-abc", "proposalId": "ydp-abc", "approvedBy": "planner-1", "agentId": "warehouse-ops-agent",
		"appointmentId": dockReq.AppointmentId, "doorCode": "WH1-DOCK-IN-01", "windowStart": "2026-12-02T15:30:00Z", "windowEnd": "2026-12-02T16:30:00Z", "expectedVersion": float64(4),
	}
	if seen := peer.seen(); len(seen) != 1 || !reflect.DeepEqual(seen[0], wantArgs) {
		t.Fatalf("peer saw %v, want exactly %v", seen, wantArgs)
	}
}

func TestRescheduleAppointment_AReplayedAnswerIsReported(t *testing.T) {
	peer := newDockPeer(t, func(args map[string]any) any {
		r := rescheduled(args).(map[string]any)
		r["data"].(map[string]any)["appointmentChange"].(map[string]any)["replayed"] = true
		return r
	})
	got, err := NewDockClient(peer.URL, nil).RescheduleAppointment(context.Background(), dockReq)
	if err != nil || !got.Replayed {
		t.Fatalf("got = %+v err = %v, want replayed", got, err)
	}
}

func TestRescheduleAppointment_SendsTheA2AVersionHeader(t *testing.T) {
	peer := newDockPeer(t, rescheduled)
	if _, err := NewDockClient(peer.URL, nil).RescheduleAppointment(context.Background(), dockReq); err != nil {
		t.Fatal(err)
	}
	versions := peer.versionHeaders()
	if len(versions) == 0 {
		t.Fatal("the peer saw no JSON-RPC request")
	}
	for _, v := range versions {
		if v == "" {
			t.Fatalf("a request carried no %s header: %v", a2a.SvcParamVersion, versions)
		}
	}
}

func TestRescheduleAppointment_ProblemMapping(t *testing.T) {
	cases := map[string]struct {
		status int
		slug   string
		want   error
	}{
		"door booked or closed (409)":  {409, "door-double-booked", ports.ErrRescheduleRejected},
		"carrier suspended (409)":      {409, "carrier-suspended", ports.ErrRescheduleRejected},
		"window in the past (422)":     {422, "window-in-past", ports.ErrRescheduleRejected},
		"stale version (412)":          {412, "precondition-failed", ports.ErrAppointmentChanged},
		"concurrent update (409)":      {409, "concurrent-update", ports.ErrAppointmentChanged},
		"unknown appointment (404)":    {404, "appointment-not-found", ports.ErrAppointmentNotFound},
		"refused arguments (400)":      {400, "invalid-argument", ports.ErrRescheduleInvalid},
		"peer internal problem (500)":  {500, "internal-error", ports.ErrDockAgentUnreachable},
		"dependency unavailable (503)": {503, "unavailable", ports.ErrDockAgentUnreachable},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			peer := newDockPeer(t, func(map[string]any) any { return dockProblem(tc.slug, "the peer's reason", tc.status) })
			_, err := NewDockClient(peer.URL, nil).RescheduleAppointment(context.Background(), dockReq)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if !strings.Contains(err.Error(), "the peer's reason") {
				t.Fatalf("error %q lost the peer's detail", err)
			}
		})
	}
}

func TestRescheduleAppointment_UnreachableAndOffContractAreTyped(t *testing.T) {
	if _, err := NewDockClient("http://127.0.0.1:1", nil).RescheduleAppointment(context.Background(), dockReq); !errors.Is(err, ports.ErrDockAgentUnreachable) {
		t.Fatalf("unreachable error = %v", err)
	}
	offContract := map[string]func(args map[string]any) any{
		"no data and no problem": func(map[string]any) any { return map[string]any{"skill": bookOrRescheduleSkill} },
		"another operation": func(args map[string]any) any {
			r := rescheduled(args).(map[string]any)
			r["data"].(map[string]any)["appointmentChange"].(map[string]any)["operation"] = "book"
			return r
		},
		"another appointment": func(args map[string]any) any {
			r := rescheduled(args).(map[string]any)
			r["data"].(map[string]any)["appointmentChange"].(map[string]any)["appointment"].(map[string]any)["appointmentId"] = "appt-other"
			return r
		},
		"attribution not echoed": func(args map[string]any) any {
			r := rescheduled(args).(map[string]any)
			r["data"].(map[string]any)["appointmentChange"].(map[string]any)["initiatedBy"] = map[string]any{"via": "a2a"}
			return r
		},
	}
	for name, answer := range offContract {
		peer := newDockPeer(t, answer)
		if _, err := NewDockClient(peer.URL, nil).RescheduleAppointment(context.Background(), dockReq); !errors.Is(err, ports.ErrDockAgentUnreachable) {
			t.Errorf("%s: error = %v, want ErrDockAgentUnreachable (whether the move happened is unknown)", name, err)
		}
	}
}

// The skill span keeps its name and carries the three G9 attributes.
func TestRescheduleAppointment_SpanCarriesTheAgenticAttributes(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	peer := newDockPeer(t, rescheduled)
	if _, err := NewDockClient(peer.URL, nil).RescheduleAppointment(context.Background(), dockReq); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, s := range rec.Ended() {
		if s.Name() != "a2a.skill "+bookOrRescheduleSkill {
			continue
		}
		found = true
		attrs := map[string]string{}
		for _, kv := range s.Attributes() {
			attrs[string(kv.Key)] = kv.Value.String()
		}
		want := map[string]string{
			authority.AttrOperationName: authority.OpInvokeAgent,
			authority.AttrAgentName:     "warehouse-ops-agent",
			authority.AttrAuthority:     "L3",
			"a2a.skill":                 bookOrRescheduleSkill,
		}
		for k, v := range want {
			if attrs[k] != v {
				t.Errorf("span attribute %s = %q, want %q (all: %v)", k, attrs[k], v, attrs)
			}
		}
	}
	if !found {
		t.Fatal("no span named \"a2a.skill book_or_reschedule_appointment\" was recorded")
	}
}
