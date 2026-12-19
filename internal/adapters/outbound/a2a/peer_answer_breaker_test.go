package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// beyondFloat64 is valid JSON that no JSON encoder emits for a float64 and that the A2A SDK refuses to decode.
const beyondFloat64 = `1E550`

func problemEnvelope(t *testing.T, data string, status int) map[string]any {
	t.Helper()
	env, ok := fuzzEnvelopeUnfiltered(json.RawMessage(data), status)
	if !ok {
		t.Fatalf("not a document: %s", data)
	}
	return env
}

// fuzzEnvelopeUnfiltered builds the envelope without the fuzz domain filter, to pin what the filter keeps out.
func fuzzEnvelopeUnfiltered(data json.RawMessage, status int) (map[string]any, bool) {
	if !json.Valid(data) {
		return nil, false
	}
	return map[string]any{"skill": "s", "data": data,
		"problem": map[string]any{"type": "t", "title": "t", "detail": "d", "status": status}}, true
}

// Observation (PBT.md): an answer whose data holds a number beyond float64 is valid JSON, but the SDK client
// refuses the whole message, so the in-band problem it carried is never seen and the call is "unreachable"
// (the documented fate of every answer that breaks the envelope contract), not the mapped problem.
func TestAnswerBeyondFloat64IsUnreachable(t *testing.T) {
	srv := newFuzzPeer(t)
	srv.set(problemEnvelope(t, beyondFloat64, 409))
	_, err := NewClient(srv.URL, nil).ReleaseNextWork(context.Background(), "p1")
	if !errors.Is(err, ports.ErrWorkPlanningUnreachable) || errors.Is(err, ports.ErrNoPendingWork) || !strings.Contains(err.Error(), "SendMessage") {
		t.Fatalf("err = %v, want the unreachable error from the SendMessage failure", err)
	}
}

// TestBreakerRefusalIsTheDocumentedOne: after BreakerFailures consecutive transport failures the next call, even
// one the peer would answer with a mappable problem, is refused with the documented breaker error (it wraps the
// port's unreachable sentinel and says so), never with the mapped error and never with a success; a fresh breaker
// (what every fuzz iteration gets, see freshBreaker) maps the same answer again.
func TestBreakerRefusalIsTheDocumentedOne(t *testing.T) {
	srv := newFuzzPeer(t)
	client := NewClient(srv.URL, nil)
	srv.set(problemEnvelope(t, beyondFloat64, 409))
	for i := 0; i < BreakerFailures; i++ {
		if _, err := client.ReleaseNextWork(context.Background(), "p1"); !errors.Is(err, ports.ErrWorkPlanningUnreachable) || strings.Contains(err.Error(), "circuit breaker open") {
			t.Fatalf("failure %d: err = %v, want a transport failure before the breaker opens", i+1, err)
		}
	}
	srv.set(problemEnvelope(t, `{}`, 409))
	got, err := client.ReleaseNextWork(context.Background(), "p1")
	want := "peer circuit breaker open after 3 consecutive failures"
	if !errors.Is(err, ports.ErrWorkPlanningUnreachable) || errors.Is(err, ports.ErrNoPendingWork) || !strings.Contains(err.Error(), want) || got != (ports.ReleasedWork{}) {
		t.Fatalf("err = %v, got = %+v, want the unreachable error saying %q", err, got, want)
	}
	freshBreaker(client.peer)
	if _, err := client.ReleaseNextWork(context.Background(), "p1"); !errors.Is(err, ports.ErrNoPendingWork) {
		t.Fatalf("with a fresh breaker the 409 must map again, got %v", err)
	}
}

// TestFuzzEnvelopeKeepsOutWhatNoPeerSends: the fuzz domain filter drops exactly the documents the SDK cannot carry.
func TestFuzzEnvelopeKeepsOutWhatNoPeerSends(t *testing.T) {
	for data, wantOK := range map[string]bool{`{}`: true, `1e308`: true, `[1.5,"x",null]`: true, beyondFloat64: false, `{"a":-1E999}`: false, `{`: false} {
		if _, ok := fuzzEnvelope([]byte(data), false, 0, "", "", ""); ok != wantOK {
			t.Errorf("fuzzEnvelope(%s) ok = %v, want %v", data, ok, wantOK)
		}
	}
}
