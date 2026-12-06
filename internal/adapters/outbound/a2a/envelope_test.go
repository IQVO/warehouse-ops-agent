package a2a

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	a2asrv "github.com/a2aproject/a2a-go/v2/a2asrv"
	"github.com/sony/gobreaker/v2"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
)

var fixedNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// capturingAgent is stubAgent that also hands the request's message to got.
func capturingAgent(t *testing.T, envelope any, got func(*a2a.Message)) *httptest.Server {
	t.Helper()
	listener, err := netListen()
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	baseURL := "http://" + listener.Addr().String()
	executor := a2asrv.AgentExecutorFunc(func(_ context.Context, ec *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
		return func(yield func(a2a.Event, error) bool) {
			got(ec.Message)
			yield(a2a.NewMessageForTask(a2a.MessageRoleAgent, ec, a2a.NewDataPart(envelope)), nil)
		}
	})
	handler := a2asrv.NewJSONRPCHandler(a2asrv.NewHandler(executor))
	card := &a2a.AgentCard{
		Name: "capturing-agent", Description: "test double", Version: "test",
		SupportedInterfaces: []*a2a.AgentInterface{a2a.NewAgentInterface(baseURL+"/", a2a.TransportProtocolJSONRPC)},
		DefaultInputModes:   []string{"application/json"}, DefaultOutputModes: []string{"application/json"},
		Skills: []a2a.AgentSkill{{ID: releaseSkill, Name: "Release the next work unit", Description: "test double skill"}},
	}
	mux := http.NewServeMux()
	mux.Handle("/", handler)
	mux.Handle(a2asrv.WellKnownAgentCardPath, a2asrv.NewStaticAgentCardHandler(card))
	hs := &httptest.Server{Listener: listener, Config: &http.Server{Handler: mux}}
	hs.Start()
	t.Cleanup(hs.Close)
	return hs
}

func testPeer(t *testing.T, baseURL string, breakerInterval, breakerOpen time.Duration) *peer {
	t.Helper()
	return &peer{baseURL: strings.TrimRight(baseURL, "/"), http: &http.Client{Timeout: 5 * time.Second},
		unreachable: errors.New("peer unreachable"), breaker: newPeerBreaker(breakerInterval, breakerOpen, "a2a-peer:test"),
		now: func() time.Time { return fixedNow }}
}

func releaseEnvelope() map[string]any {
	return map[string]any{"skill": releaseSkill, "data": map[string]any{"released": []any{}}, "problem": nil}
}

func TestAsk_CarriesTheEnvelopeInTheMetadataAndOnTheSpan(t *testing.T) {
	rec := tracetest.NewSpanRecorder()
	prev := otel.GetTracerProvider()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(rec)))
	t.Cleanup(func() { otel.SetTracerProvider(prev) })

	var wire map[string]any
	hs := capturingAgent(t, releaseEnvelope(), func(m *a2a.Message) { wire = m.Metadata })
	p := testPeer(t, hs.URL, time.Hour, time.Hour)
	ctx := WithEnvelope(context.Background(), controlenvelope.New("goal-42", fixedNow))
	if _, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P1"}); err != nil {
		t.Fatalf("ask: %v", err)
	}
	if wire == nil || wire[controlenvelope.MetaGoalID] != "goal-42" || wire[controlenvelope.MetaDeadline] != "2026-12-05T12:05:00Z" {
		t.Fatalf("message metadata = %v", wire)
	}
	if hop, ok := wire[controlenvelope.MetaHop].(float64); !ok || hop != 1 {
		t.Fatalf("the wire must carry the delegation's hop 1, got %v", wire[controlenvelope.MetaHop])
	}
	var spanGoal, spanHop string
	for _, s := range rec.Ended() {
		if s.Name() != "a2a.skill "+releaseSkill {
			continue
		}
		for _, a := range s.Attributes() {
			if a.Key == controlenvelope.MetaGoalID {
				spanGoal = a.Value.String()
			}
			if a.Key == controlenvelope.MetaHop {
				spanHop = a.Value.String()
			}
		}
	}
	if spanGoal != "goal-42" || spanHop != "1" {
		t.Fatalf("span carries goal %q hop %q, want goal-42 and 1", spanGoal, spanHop)
	}
}

func TestAsk_WithoutAnEnvelopeStillStampsAFreshGoal(t *testing.T) {
	var wire map[string]any
	hs := capturingAgent(t, releaseEnvelope(), func(m *a2a.Message) { wire = m.Metadata })
	p := testPeer(t, hs.URL, time.Hour, time.Hour)
	if _, err := p.ask(context.Background(), releaseSkill, map[string]any{"pathId": "P1"}); err != nil {
		t.Fatalf("ask: %v", err)
	}
	if id, _ := wire[controlenvelope.MetaGoalID].(string); !strings.HasPrefix(id, "goal-") || wire[controlenvelope.MetaHop] != float64(1) {
		t.Fatalf("a caller without an envelope must still delegate under a goal: %v", wire)
	}
}

func TestAsk_RefusesTheThirdHopAndTheExpiredGoalBeforeTheWire(t *testing.T) {
	reached := 0
	hs := capturingAgent(t, releaseEnvelope(), func(*a2a.Message) { reached++ })
	p := testPeer(t, hs.URL, time.Hour, time.Hour)
	root := controlenvelope.New("goal-1", fixedNow)
	second, _ := root.ForDelegation()
	third, _ := second.ForDelegation()
	_, err := p.ask(WithEnvelope(context.Background(), third), releaseSkill, map[string]any{"pathId": "P1"})
	if err == nil || !errors.Is(err, p.unreachable) || !strings.Contains(err.Error(), "two delegation hops") {
		t.Fatalf("a goal at two hops must not be delegated again, got %v", err)
	}
	expired := controlenvelope.New("goal-2", fixedNow.Add(-controlenvelope.GoalDeadline-time.Second))
	_, err = p.ask(WithEnvelope(context.Background(), expired), releaseSkill, map[string]any{"pathId": "P1"})
	if err == nil || !errors.Is(err, p.unreachable) || !strings.Contains(err.Error(), "deadline passed") {
		t.Fatalf("an expired goal must be refused, got %v", err)
	}
	if reached != 0 {
		t.Fatalf("a refused call must never reach the peer, %d did", reached)
	}
}

func TestAsk_RepeatGuardRefusesTheIdenticalCallWithinAGoal(t *testing.T) {
	reached := 0
	hs := capturingAgent(t, releaseEnvelope(), func(*a2a.Message) { reached++ })
	p := testPeer(t, hs.URL, time.Hour, time.Hour)
	ctx := WithEnvelope(context.Background(), controlenvelope.New("goal-3", fixedNow))
	if _, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P1"}); err != nil {
		t.Fatalf("first ask: %v", err)
	}
	_, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P1"})
	if err == nil || !errors.Is(err, p.unreachable) || !strings.Contains(err.Error(), "already asked") {
		t.Fatalf("the identical call must be refused, got %v", err)
	}
	if _, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P2"}); err != nil {
		t.Fatalf("other arguments are a different call: %v", err)
	}
	other := WithEnvelope(context.Background(), controlenvelope.New("goal-4", fixedNow))
	if _, err := p.ask(other, releaseSkill, map[string]any{"pathId": "P1"}); err != nil {
		t.Fatalf("the guard is per goal: %v", err)
	}
	if reached != 3 {
		t.Fatalf("reached the peer %d times, want 3", reached)
	}
}

func TestAsk_PeerBreakerOpensAfterThreeFailuresAndProbesAgainLater(t *testing.T) {
	hits := 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hits++; w.WriteHeader(http.StatusInternalServerError) }))
	t.Cleanup(hs.Close)
	p := testPeer(t, hs.URL, 200*time.Millisecond, 40*time.Millisecond)
	ctx := WithEnvelope(context.Background(), controlenvelope.New("goal-5", fixedNow))
	for i := 0; i < BreakerFailures; i++ {
		if _, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P" + strings.Repeat("x", i+1)}); err == nil {
			t.Fatalf("call %d must fail on the card fetch", i+1)
		}
	}
	if hits != BreakerFailures {
		t.Fatalf("hits = %d, want %d", hits, BreakerFailures)
	}
	_, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P-open"})
	if err == nil || !errors.Is(err, p.unreachable) || !strings.Contains(err.Error(), "circuit breaker open") {
		t.Fatalf("the fourth call must be refused by the breaker, got %v", err)
	}
	if hits != BreakerFailures {
		t.Fatalf("an open breaker must not reach the peer: hits = %d", hits)
	}
	time.Sleep(60 * time.Millisecond) // the breaker's open window passes: one probe is let through
	_, err = p.ask(ctx, releaseSkill, map[string]any{"pathId": "P-probe"})
	if err == nil || strings.Contains(err.Error(), "circuit breaker open") {
		t.Fatalf("the half-open probe must reach the peer and fail there, got %v", err)
	}
	if hits != BreakerFailures+1 {
		t.Fatalf("the probe must be exactly one request: hits = %d", hits)
	}
}

func TestEnvelopeFrom_ReturnsTheCarriedEnvelope(t *testing.T) {
	e := controlenvelope.New("goal-9", fixedNow)
	if got := EnvelopeFrom(WithEnvelope(context.Background(), e), fixedNow); got != e {
		t.Fatal("the carried envelope must come back as is")
	}
	fresh := EnvelopeFrom(context.Background(), fixedNow)
	if fresh.GoalID == e.GoalID || fresh.Hop != 0 || fresh.Deadline != fixedNow.Add(controlenvelope.GoalDeadline) {
		t.Fatalf("a context without an envelope gets a fresh root: %+v", fresh)
	}
}

type recordingStates struct {
	mu     sync.Mutex
	states []string
}

func (r *recordingStates) SetState(dependency string, state int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.states = append(r.states, fmt.Sprintf("%s=%d", dependency, state))
}

func TestPeerBreaker_ReportsItsStateChanges(t *testing.T) {
	rec := &recordingStates{}
	SetPeerBreakerRecorder(rec)
	t.Cleanup(func() { SetPeerBreakerRecorder(nil) })
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) }))
	t.Cleanup(hs.Close)
	p := testPeer(t, hs.URL, 200*time.Millisecond, 40*time.Millisecond)
	ctx := WithEnvelope(context.Background(), controlenvelope.New("goal-m", fixedNow))
	for i := 0; i < BreakerFailures; i++ {
		if _, err := p.ask(ctx, releaseSkill, map[string]any{"pathId": "P" + strings.Repeat("y", i+1)}); err == nil {
			t.Fatalf("call %d must fail on the card fetch", i+1)
		}
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	var opened bool
	for _, s := range rec.states {
		if strings.HasPrefix(s, "a2a-peer:") && strings.HasSuffix(s, "="+fmt.Sprint(int64(gobreaker.StateOpen))) {
			opened = true
		}
	}
	if !opened {
		t.Fatalf("the breaker's open state must reach the recorder under the peer's dependency label: %v", rec.states)
	}
}
