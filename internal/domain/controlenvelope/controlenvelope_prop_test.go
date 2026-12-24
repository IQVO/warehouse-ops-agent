package controlenvelope

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// envNode is the model of one envelope in a delegation chain: its own budget spent and repeat-guard keys.
type envNode struct {
	env   *Envelope
	hop   int
	spent int
	seen  map[string]bool
}

// envHarness drives one root goal and its delegation chain against the model.
type envHarness struct {
	cov   *modelCoverage
	goal  string
	chain []*envNode
}

func (h *envHarness) cur() *envNode { return h.chain[len(h.chain)-1] }

func (h *envHarness) delegate(t *rapid.T) {
	n := h.cur()
	child, err := n.env.ForDelegation()
	if n.hop+1 > MaxHops {
		if !errors.Is(err, ErrHopLimit) || child != nil {
			t.Fatalf("a delegation at hop %d must hit ErrHopLimit, got %v, %v", n.hop, child, err)
		}
		h.cov.reach("refused hop limit")
		return
	}
	if err != nil || child.Hop != n.hop+1 || child.GoalID != h.goal || !child.Deadline.Equal(n.env.Deadline) ||
		child.ToolBudget != ToolBudget || child.ToolCalls() != 0 || child.Seen("any") {
		t.Fatalf("delegation from hop %d = %+v, %v", n.hop, child, err)
	}
	h.chain = append(h.chain, &envNode{env: child, hop: n.hop + 1, seen: map[string]bool{}})
	h.cov.reach(fmt.Sprintf("hop %d", n.hop+1))
}

func (h *envHarness) back(*rapid.T) {
	if len(h.chain) > 1 {
		h.chain = h.chain[:len(h.chain)-1]
	}
}

// admit spends 1..ToolBudget+2 tool calls in a row on the current hop (in one step, so the
// budget's edge is reached at rapid's default step count), each checked against the model.
func (h *envHarness) admit(t *rapid.T) {
	n := h.cur()
	calls := rapid.SampledFrom([]int{1, 1, 2, ToolBudget - 1, ToolBudget, ToolBudget + 1, ToolBudget + 2}).Draw(t, "calls")
	for range calls {
		err := n.env.AdmitToolCall()
		if n.spent >= ToolBudget {
			if !errors.Is(err, ErrToolBudget) {
				t.Fatalf("call %d must hit ErrToolBudget, got %v", n.spent+1, err)
			}
			h.cov.reach("refused tool budget")
			continue
		}
		if err != nil {
			t.Fatalf("call %d within the budget: %v", n.spent+1, err)
		}
		n.spent++
		if n.spent == ToolBudget {
			h.cov.reach("budget spent")
		}
	}
}

func (h *envHarness) record(t *rapid.T) {
	n := h.cur()
	key := rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "key")
	n.env.Record(key)
	n.seen[key] = true
}

// seen is the repeat guard's read: a recorded call is seen on its own hop only.
func (h *envHarness) seenAction(t *rapid.T) {
	n := h.cur()
	key := rapid.SampledFrom([]string{"a", "b", "c", "d"}).Draw(t, "key")
	if got := n.env.Seen(key); got != n.seen[key] {
		t.Fatalf("hop %d Seen(%q) = %v, model %v", n.hop, key, got, n.seen[key])
	}
	if n.seen[key] {
		h.cov.reach("repeat seen")
	}
}

func (h *envHarness) clock(t *rapid.T) {
	n := h.cur()
	offset := rapid.OneOf(rapid.SampledFrom([]int64{0, -1, 1}), rapid.Int64Range(-int64(2*GoalDeadline), int64(2*GoalDeadline))).Draw(t, "offset")
	now := n.env.Deadline.Add(time.Duration(offset))
	want := n.env.Deadline.Sub(now)
	if want < 0 {
		want = 0
	}
	if got := n.env.Remaining(now); got != want {
		t.Fatalf("Remaining(%v) = %v, want %v", now, got, want)
	}
	if got, want := n.env.Expired(now), offset >= 0; got != want {
		t.Fatalf("Expired(%v) = %v, want %v", now, got, want)
	}
	if offset >= 0 {
		h.cov.reach("expired")
	} else {
		h.cov.reach("live")
	}
}

func (h *envHarness) check(t *rapid.T) {
	for _, n := range h.chain {
		if n.env.ToolCalls() != n.spent || n.env.ToolCalls() > ToolBudget {
			t.Fatalf("hop %d ToolCalls = %d, model %d (budget %d)", n.hop, n.env.ToolCalls(), n.spent, ToolBudget)
		}
		for _, k := range []string{"a", "b", "c", "d"} {
			if n.env.Seen(k) != n.seen[k] {
				t.Fatalf("hop %d Seen(%q) = %v, model %v", n.hop, k, n.env.Seen(k), n.seen[k])
			}
		}
		md := n.env.Metadata()
		if md[MetaGoalID] != h.goal || md[MetaHop] != n.hop || md[MetaDeadline] != n.env.Deadline.UTC().Format(time.RFC3339) {
			t.Fatalf("hop %d Metadata = %v", n.hop, md)
		}
		if n.hop > MaxHops {
			t.Fatalf("hop %d beyond MaxHops %d", n.hop, MaxHops)
		}
	}
}

func runEnvelopeModel(t *rapid.T, cov *modelCoverage) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC).Add(time.Duration(rapid.Int64Range(0, 1e12).Draw(t, "start")))
	goal := rapid.StringN(0, 20, 40).Draw(t, "goal")
	root := New(goal, now)
	if root.Hop != 0 || root.ToolBudget != ToolBudget || !root.Deadline.Equal(now.Add(GoalDeadline)) || root.ToolCalls() != 0 {
		t.Fatalf("root = %+v", root)
	}
	h := &envHarness{cov: cov, goal: goal, chain: []*envNode{{env: root, seen: map[string]bool{}}}}
	cov.repeat(t, map[string]func(*rapid.T){
		"delegate": h.delegate, "back": h.back, "admit": h.admit, "record": h.record, "seen": h.seenAction, "clock": h.clock,
	}, h.check)
}

// TestEnvelopeDelegationChainProp: random delegations, tool calls, repeat-guard records and clock reads keep
// every envelope of the chain equal to its model: at most two hops (the third delegation is ErrHopLimit and
// creates nothing), each hop spends its own budget (a delegation does not touch its parent), the budget
// refuses every call over it without counting it, the repeat guard is per hop, expiry is exact (dead AT the
// deadline), and the wire metadata always says the goal, hop and deadline.
func TestEnvelopeDelegationChainProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runEnvelopeModel(t, nil) })
}

// TestEnvelopeDelegationChainPropCoverage: at rapid's default 100 checks the generator runs every action and
// reaches both delegation hops, the hop limit, a spent and an over-spent budget, a repeat-guard hit, and both
// sides of the deadline.
func TestEnvelopeDelegationChainPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runEnvelopeModel(t, cov) })
	cov.require(t, "hop 1", "hop 2", "refused hop limit", "budget spent", "refused tool budget", "repeat seen", "expired", "live")
}

func propArgs() *rapid.Generator[map[string]any] {
	return rapid.Map(rapid.MapOfN(rapid.SampledFrom([]string{"pathId", "k", "a/b"}), rapid.SampledFrom([]string{"p1", "p2", ""}), 0, 3),
		func(m map[string]string) map[string]any {
			out := make(map[string]any, len(m))
			for k, v := range m {
				out[k] = v
			}
			return out
		})
}

// TestRepeatKeyIdentifiesTheCallProp: the repeat guard's key is deterministic, and two calls share a key
// exactly when peer, skill and arguments are all equal; the key always names the peer and the skill.
func TestRepeatKeyIdentifiesTheCallProp(t *testing.T) {
	alphabet := rapid.StringOfN(rapid.SampledFrom([]rune{'a', 'b', '/', 0}), 0, 3, -1)
	rapid.Check(t, func(t *rapid.T) {
		p1, s1, a1 := alphabet.Draw(t, "peer1"), alphabet.Draw(t, "skill1"), propArgs().Draw(t, "args1")
		p2, s2, a2 := alphabet.Draw(t, "peer2"), alphabet.Draw(t, "skill2"), propArgs().Draw(t, "args2")
		k1, k2 := RepeatKey(p1, s1, a1), RepeatKey(p2, s2, a2)
		if k1 != RepeatKey(p1, s1, a1) {
			t.Fatalf("RepeatKey is not deterministic for %q %q %v", p1, s1, a1)
		}
		same := p1 == p2 && s1 == s2 && reflect.DeepEqual(a1, a2)
		if same != (k1 == k2) {
			t.Fatalf("(%q,%q,%v) vs (%q,%q,%v): keys %q, %q; same call = %v", p1, s1, a1, p2, s2, a2, k1, k2, same)
		}
		if len(k1) < len(p1)+len(s1)+2 || k1[:len(p1)+len(s1)+2] != p1+"/"+s1+"/" {
			t.Fatalf("key %q does not start with peer/skill/", k1)
		}
	})
}

// TestFromContextCarriesTheEnvelopeOrStartsAFreshRootProp: a carried envelope comes back as itself, otherwise a
// root goal with the policy defaults and a fresh goal- id.
func TestFromContextCarriesTheEnvelopeOrStartsAFreshRootProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
		fresh := FromContext(context.Background(), now)
		if fresh.Hop != 0 || fresh.ToolBudget != ToolBudget || !fresh.Deadline.Equal(now.Add(GoalDeadline)) || len(fresh.GoalID) != len("goal-")+16 || fresh.GoalID[:5] != "goal-" {
			t.Fatalf("fresh root = %+v", fresh)
		}
		carried := New(rapid.String().Draw(t, "goal"), now)
		if got := FromContext(WithContext(context.Background(), carried), now.Add(time.Hour)); got != carried {
			t.Fatalf("FromContext did not return the carried envelope")
		}
	})
}
