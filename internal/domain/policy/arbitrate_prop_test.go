package policy

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"pgregory.net/rapid"
)

var propActions = []RecommendedAction{ActionAssignLabor, ActionReleaseNextWork, FlowBalanceActionHold}

func propRationale() *rapid.Generator[string] {
	return rapid.OneOf(
		rapid.StringN(0, 12, -1),
		rapid.Map(rapid.IntRange(MaxRationaleRunes-2, MaxRationaleRunes+2), func(n int) string { return strings.Repeat("é", n) }),
	)
}

// propPlan draws plans around every boundary of the guard: actions inside and outside the closed set, heads
// from -1 to MaxProposedHeads+1, rationales empty, short and at the rune limit.
func propPlan() *rapid.Generator[PlanProposal] {
	return rapid.Custom(func(t *rapid.T) PlanProposal {
		action := rapid.OneOf(
			rapid.SampledFrom(propActions),
			rapid.Map(rapid.SampledFrom([]string{"", "Hold", "revoke_reservation", "complete_task", "assign_labor "}), func(s string) RecommendedAction { return RecommendedAction(s) }),
		).Draw(t, "action")
		return PlanProposal{
			RecommendedAction: action,
			ProposedHeads:     rapid.IntRange(-1, MaxProposedHeads+1).Draw(t, "heads"),
			Rationale:         propRationale().Draw(t, "rationale"),
		}
	})
}

func propLegal(p PlanProposal) bool {
	known := p.RecommendedAction == ActionAssignLabor || p.RecommendedAction == ActionReleaseNextWork || p.RecommendedAction == FlowBalanceActionHold
	heads := p.ProposedHeads >= 0 && p.ProposedHeads <= MaxProposedHeads
	if p.RecommendedAction == ActionAssignLabor {
		heads = p.ProposedHeads >= 1 && p.ProposedHeads <= MaxProposedHeads
	} else if p.ProposedHeads != 0 {
		heads = false
	}
	n := utf8.RuneCountInString(p.Rationale)
	return known && heads && n >= 1 && n <= MaxRationaleRunes
}

// TestValidatePlanAcceptsExactlyTheLegalPlansProp: the guard on the LLM's submit_plan answer accepts a plan
// exactly when its action is in the closed set, heads are 1..50 for assign_labor and 0 otherwise, and the
// rationale is 1..1000 characters; everything else is ErrInvalidPlan.
func TestValidatePlanAcceptsExactlyTheLegalPlansProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		p := propPlan().Draw(t, "plan")
		err := ValidatePlan(p)
		if want := propLegal(p); (err == nil) != want {
			t.Fatalf("ValidatePlan(%q, %d, %d runes) = %v, legal = %v", p.RecommendedAction, p.ProposedHeads, utf8.RuneCountInString(p.Rationale), err, want)
		}
	})
}

func propDecision() *rapid.Generator[Decision] {
	return rapid.Custom(func(t *rapid.T) Decision {
		return Decision{
			PathId:            rapid.StringN(0, 8, -1).Draw(t, "path"),
			RecommendedAction: rapid.SampledFrom(propActions).Draw(t, "detAction"),
			ProposedHeads:     rapid.IntRange(0, MaxProposedHeads).Draw(t, "detHeads"),
			Rationale:         rapid.StringN(0, 12, -1).Draw(t, "detRationale"),
			Partial:           rapid.Bool().Draw(t, "partial"),
			MissingSignals:    rapid.SliceOfN(rapid.StringN(0, 4, -1), 0, 2).Draw(t, "missing"),
		}
	})
}

// assertArbitration checks one arbitration against the rule: only mode on with a usable plan takes the plan's
// action, heads and rationale; every other combination keeps the deterministic decision verbatim.
func assertArbitration(t *rapid.T, det Decision, plan *PlanProposal, mode LLMMode, usable bool, got Arbitration) {
	switch {
	case usable && mode == LLMOn:
		want := det
		want.RecommendedAction, want.ProposedHeads, want.Rationale = plan.RecommendedAction, plan.ProposedHeads, plan.Rationale
		if got.Source != SourceLLM || !reflectEqualDecision(got.Decision, want) {
			t.Fatalf("on+valid: got %+v, want source llm and %+v", got, want)
		}
	case mode == LLMOn:
		if got.Source != SourceFallback || !reflectEqualDecision(got.Decision, det) {
			t.Fatalf("on+unusable plan must fall back to the deterministic decision: %+v", got)
		}
	default:
		if got.Source != SourceDeterministic || !reflectEqualDecision(got.Decision, det) {
			t.Fatalf("mode %s must keep the deterministic decision: %+v", mode, got)
		}
	}
}

// TestArbitrateNeverLetsAnInvalidPlanActProp: only mode on with a valid plan changes the decision, and then
// exactly its action, heads and rationale; every other combination (off, shadow, an error, no plan, an invalid
// plan) keeps the deterministic decision verbatim, and the source and agreement flag say what happened.
func TestArbitrateNeverLetsAnInvalidPlanActProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		det := propDecision().Draw(t, "decision")
		mode := rapid.SampledFrom([]LLMMode{LLMOff, LLMShadow, LLMOn}).Draw(t, "mode")
		var plan *PlanProposal
		if rapid.Bool().Draw(t, "hasPlan") {
			p := propPlan().Draw(t, "plan")
			plan = &p
		}
		var planErr error
		if rapid.Bool().Draw(t, "hasErr") {
			planErr = ErrInvalidPlan
		}
		got := Arbitrate(det, plan, planErr, mode)
		usable := mode != LLMOff && planErr == nil && plan != nil && ValidatePlan(*plan) == nil
		assertArbitration(t, det, plan, mode, usable, got)
		if usable != (got.Agree != nil) {
			t.Fatalf("Agree set = %v, usable plan = %v", got.Agree != nil, usable)
		}
		if usable && *got.Agree != (plan.RecommendedAction == det.RecommendedAction) {
			t.Fatalf("Agree = %v for plan %q vs deterministic %q", *got.Agree, plan.RecommendedAction, det.RecommendedAction)
		}
		if mode != LLMOff && !usable && got.Reason == "" {
			t.Fatalf("a refused plan must say why: %+v", got)
		}
		if got.Decision.RecommendedAction != ActionAssignLabor && got.Decision.RecommendedAction != ActionReleaseNextWork && got.Decision.RecommendedAction != FlowBalanceActionHold {
			t.Fatalf("the outcome carries an action outside the closed set: %q", got.Decision.RecommendedAction)
		}
	})
}

func reflectEqualDecision(a, b Decision) bool {
	if a.PathId != b.PathId || a.RecommendedAction != b.RecommendedAction || a.ProposedHeads != b.ProposedHeads ||
		a.Rationale != b.Rationale || a.Partial != b.Partial || len(a.MissingSignals) != len(b.MissingSignals) {
		return false
	}
	for i := range a.MissingSignals {
		if a.MissingSignals[i] != b.MissingSignals[i] {
			return false
		}
	}
	return true
}

// TestParseLLMModeIsClosedProp: the three modes round-trip, the empty string is off, and every other string is
// an error that names the offending value (never a silent fallback to off).
func TestParseLLMModeIsClosedProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.OneOf(rapid.SampledFrom([]string{"off", "shadow", "on", "", "ON", "Off", " on", "shadow\n"}), rapid.StringN(0, 8, -1)).Draw(t, "raw")
		mode, err := ParseLLMMode(raw)
		switch raw {
		case "off", "shadow", "on":
			if err != nil || string(mode) != raw {
				t.Fatalf("ParseLLMMode(%q) = %q, %v", raw, mode, err)
			}
		case "":
			if err != nil || mode != LLMOff {
				t.Fatalf("ParseLLMMode(\"\") = %q, %v, want off", mode, err)
			}
		default:
			if err == nil || mode != "" || !strings.Contains(err.Error(), fmt.Sprintf("%q", raw)) {
				t.Fatalf("ParseLLMMode(%q) = %q, %v, want an error naming the value", raw, mode, err)
			}
		}
	})
}
