package controlenvelope

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func TestNew_IsTheRootWithThePolicyDefaults(t *testing.T) {
	e := New("goal-1", t0)
	if GoalDeadline != 5*time.Minute {
		t.Fatalf("policy default deadline = %v, want 5m", GoalDeadline)
	}
	if e.GoalID != "goal-1" || e.Hop != 0 || e.ToolBudget != ToolBudget || e.Deadline != t0.Add(GoalDeadline) {
		t.Fatalf("root = %+v", e)
	}
	if e.Remaining(t0) != GoalDeadline || e.Expired(t0) {
		t.Fatalf("a fresh goal is not expired and has the whole deadline: %v %v", e.Remaining(t0), e.Expired(t0))
	}
}

func TestForDelegation_StopsAtTwoHopsAndKeepsTheGoal(t *testing.T) {
	root := New("goal-1", t0)
	one, err := root.ForDelegation()
	if err != nil || one.Hop != 1 || one.GoalID != root.GoalID || one.Deadline != root.Deadline || one.ToolBudget != ToolBudget {
		t.Fatalf("first delegation = %+v, %v", one, err)
	}
	two, err := one.ForDelegation()
	if err != nil || two.Hop != 2 {
		t.Fatalf("second delegation = %+v, %v", two, err)
	}
	if _, err := two.ForDelegation(); !errors.Is(err, ErrHopLimit) {
		t.Fatalf("a third hop must hit the hop limit, got %v", err)
	}
	if root.Hop != 0 {
		t.Fatalf("a delegation must not move the root: %d", root.Hop)
	}
}

func TestDeadline_RemainingIsNeverNegativeAndExpiryIsExact(t *testing.T) {
	e := New("g", t0)
	if r := e.Remaining(t0.Add(GoalDeadline / 2)); r != GoalDeadline/2 {
		t.Fatalf("half way: %v", r)
	}
	if !e.Expired(e.Deadline) || e.Expired(e.Deadline.Add(-time.Nanosecond)) {
		t.Fatal("the deadline is the first expired instant")
	}
	if r := e.Remaining(t0.Add(GoalDeadline + time.Minute)); r != 0 {
		t.Fatalf("past the deadline remaining must be 0, got %v", r)
	}
}

func TestAdmitToolCall_RefusesTheCallOverTheBudget(t *testing.T) {
	e := New("g", t0)
	for i := 0; i < ToolBudget; i++ {
		if err := e.AdmitToolCall(); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	if err := e.AdmitToolCall(); !errors.Is(err, ErrToolBudget) {
		t.Fatalf("call %d must hit the budget, got %v", ToolBudget+1, err)
	}
	if e.ToolCalls() != ToolBudget {
		t.Fatalf("spent %d, want %d", e.ToolCalls(), ToolBudget)
	}
}

func TestRepeatGuard_IsPerPeerSkillAndArguments(t *testing.T) {
	e := New("g", t0)
	a := RepeatKey("wes-work-planning", "release_next_work", map[string]any{"pathId": "P1"})
	if e.Seen(a) {
		t.Fatal("nothing recorded yet")
	}
	e.Record(a)
	if !e.Seen(a) {
		t.Fatal("recorded call not seen")
	}
	if e.Seen(RepeatKey("wes-work-planning", "release_next_work", map[string]any{"pathId": "P2"})) ||
		e.Seen(RepeatKey("workforce-management", "release_next_work", map[string]any{"pathId": "P1"})) ||
		e.Seen(RepeatKey("wes-work-planning", "assign_labor", map[string]any{"pathId": "P1"})) {
		t.Fatal("other arguments, peer or skill must not match")
	}
	if e.Seen(RepeatKey("wes-work-planning", "release_next_work", map[string]any{"other": "x"})) {
		t.Fatal("a different argument set must not match")
	}
	if RepeatKey("p", "s", map[string]any{"b": 1, "a": 2}) != RepeatKey("p", "s", map[string]any{"a": 2, "b": 1}) {
		t.Fatal("key order must not matter")
	}
	e2 := &Envelope{}
	e2.Record("k") // nil map must be initialised lazily
	if !e2.Seen("k") {
		t.Fatal("zero envelope must record")
	}
}

func TestMetadata_CarriesGoalHopAndDeadline(t *testing.T) {
	m := New("goal-7", t0).Metadata()
	if m[MetaGoalID] != "goal-7" || m[MetaHop] != 0 || m[MetaDeadline] != "2026-12-05T12:05:00Z" {
		t.Fatalf("metadata = %v", m)
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) == 0 {
		t.Fatalf("metadata must serialise: %v", err)
	}
}

func TestRepeatKey_IsThePinnedCanonicalForm(t *testing.T) {
	// sha256 of peer NUL skill NUL canonical JSON, first 8 bytes: pins the key so a
	// change of form (another hash input, a non-JSON fallback) is a visible break.
	sum := sha256.Sum256([]byte("p\x00s\x00{\"a\":1}"))
	want := "p/s/" + hex.EncodeToString(sum[:8])
	if got := RepeatKey("p", "s", map[string]any{"a": 1}); got != want {
		t.Fatalf("key = %q, want the canonical-JSON hash %q", got, want)
	}
	if len(want) != len("p/s/")+16 || want[:4] != "p/s/" {
		t.Fatalf("key form = %q", want)
	}
	if want != RepeatKey("p", "s", map[string]any{"a": 1.0}) {
		t.Fatal("1 and 1.0 marshal to the same canonical JSON")
	}
	unmarshalable := map[string]any{"fn": func() {}}
	fallback := RepeatKey("p", "s", unmarshalable)
	if len(fallback) != len(want) || fallback == want {
		t.Fatalf("unmarshalable arguments fall back to a deterministic key of the same form: %q", fallback)
	}
	if RepeatKey("p", "s", unmarshalable) != fallback {
		t.Fatal("the fallback must be deterministic for the same arguments")
	}
}

func TestContext_CarriesTheEnvelopeOrStartsAFreshGoal(t *testing.T) {
	e := New("goal-c", t0)
	if FromContext(WithContext(context.Background(), e), t0) != e {
		t.Fatal("the carried envelope must come back as is")
	}
	fresh := FromContext(context.Background(), t0)
	if fresh.Hop != 0 || fresh.Deadline != t0.Add(GoalDeadline) || !strings.HasPrefix(fresh.GoalID, "goal-") || fresh.GoalID == e.GoalID {
		t.Fatalf("a context without an envelope gets a fresh root: %+v", fresh)
	}
	if ContextKey() == nil {
		t.Fatal("the carrier's key must be usable")
	}
	ids := map[string]bool{}
	for i := 0; i < 64; i++ {
		ids[NewGoalID()] = true
	}
	if len(ids) != 64 {
		t.Fatalf("goal ids must not repeat: %d distinct of 64", len(ids))
	}
}
