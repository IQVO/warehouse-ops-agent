package policy

import (
	"errors"
	"testing"
)

// FuzzValidatePlan: the guard on the model's submit_plan answer never panics, answers nil or ErrInvalidPlan,
// accepts only a plan inside the closed action set with in-range heads and a bounded non-empty rationale, and
// Arbitrate never lets a plan the guard refuses change the decision.
func FuzzValidatePlan(f *testing.F) {
	f.Add("assign_labor", 3, "two heads short")
	f.Add("hold", 0, "missing signals")
	f.Add("release_next_work", 0, "backlog over wip")
	f.Add("assign_labor", 0, "x")
	f.Add("hold", 1, "x")
	f.Add("revoke_reservation", 0, "x")
	f.Add("", -1, "")
	f.Fuzz(func(t *testing.T, action string, heads int, rationale string) {
		p := PlanProposal{RecommendedAction: RecommendedAction(action), ProposedHeads: heads, Rationale: rationale}
		err := ValidatePlan(p)
		if err != nil && !errors.Is(err, ErrInvalidPlan) {
			t.Fatalf("ValidatePlan error %v is not ErrInvalidPlan", err)
		}
		if (err == nil) != propLegal(p) {
			t.Fatalf("ValidatePlan(%q, %d, %q) = %v, legal = %v", action, heads, rationale, err, propLegal(p))
		}
		det := Decision{RecommendedAction: FlowBalanceActionHold, Rationale: "deterministic"}
		got := Arbitrate(det, &p, nil, LLMOn)
		if err != nil && (got.Source != SourceFallback || got.Decision.RecommendedAction != det.RecommendedAction || got.Decision.Rationale != det.Rationale) {
			t.Fatalf("a refused plan changed the decision: %+v", got)
		}
	})
}

// FuzzParseLLMMode: any string is one of the three modes (or empty = off) or an error, never a silent default.
func FuzzParseLLMMode(f *testing.F) {
	for _, s := range []string{"", "off", "shadow", "on", "ON", " on", "on\n", "\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, raw string) {
		mode, err := ParseLLMMode(raw)
		known := raw == "off" || raw == "shadow" || raw == "on"
		switch {
		case err == nil && !known && (raw != "" || mode != LLMOff):
			t.Fatalf("ParseLLMMode(%q) = %q accepted an unknown mode", raw, mode)
		case err != nil && (known || raw == ""):
			t.Fatalf("ParseLLMMode(%q) refused a documented value: %v", raw, err)
		case err == nil && !known && mode != LLMOff:
			t.Fatalf("ParseLLMMode(%q) = %q", raw, mode)
		}
	})
}
