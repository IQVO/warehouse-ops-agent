package policy

import (
	"slices"
	"sort"
	"testing"

	"pgregory.net/rapid"
)

func propWes() *rapid.Generator[*RebalanceSignal] {
	return rapid.Custom(func(t *rapid.T) *RebalanceSignal {
		if rapid.Bool().Draw(t, "wesMissing") {
			return nil
		}
		return &RebalanceSignal{
			Source: "wes", PathId: "p1",
			Action:       rapid.SampledFrom([]RebalanceAction{RebalanceNoActionNeeded, RebalanceThrottleUpstream, RebalanceReassignLabor}).Draw(t, "wesAction"),
			BacklogDepth: rapid.IntRange(0, 100).Draw(t, "backlog"),
			WIP:          rapid.IntRange(0, 100).Draw(t, "wip"),
		}
	})
}

func propWfm() *rapid.Generator[*StaffingSignal] {
	return rapid.Custom(func(t *rapid.T) *StaffingSignal {
		if rapid.Bool().Draw(t, "wfmMissing") {
			return nil
		}
		return &StaffingSignal{
			Source: "wfm", PathId: "p1",
			PlannedHeads: rapid.IntRange(0, 120).Draw(t, "planned"),
			ActiveHeads:  rapid.IntRange(0, 120).Draw(t, "active"),
			Understaffed: rapid.Bool().Draw(t, "understaffed"),
		}
	})
}

func propFe() *rapid.Generator[*StuckTasksSignal] {
	return rapid.Custom(func(t *rapid.T) *StuckTasksSignal {
		if rapid.Bool().Draw(t, "feMissing") {
			return nil
		}
		return &StuckTasksSignal{Source: "fe", Count: rapid.IntRange(0, 5).Draw(t, "stuck")}
	})
}

func propMissing(wes *RebalanceSignal, wfm *StaffingSignal, fe *StuckTasksSignal) []string {
	var missing []string
	if wes == nil {
		missing = append(missing, "wes-work-planning.get_rebalance_recommendation")
	}
	if wfm == nil {
		missing = append(missing, "workforce-management.get_staffing_gap")
	}
	if fe == nil {
		missing = append(missing, "fulfillment-execution.diagnose_stuck_tasks")
	}
	return missing
}

func assertReleasePreconditions(t *rapid.T, d Decision, wes *RebalanceSignal, wfm *StaffingSignal, fe *StuckTasksSignal) {
	if wes == nil || wfm == nil || fe == nil {
		t.Fatalf("release_next_work with a missing signal: %+v", d)
	}
	if wes.Action != RebalanceNoActionNeeded || fe.Count != 0 || wfm.Understaffed || d.Partial || len(d.MissingSignals) != 0 || d.ProposedHeads != 0 {
		t.Fatalf("release_next_work on %+v %+v %+v: %+v", wes, wfm, fe, d)
	}
}

func assertAssignPreconditions(t *rapid.T, d Decision, wes *RebalanceSignal, wfm *StaffingSignal) {
	if wes == nil || wfm == nil {
		t.Fatalf("assign_labor with a missing signal: %+v", d)
	}
	if wes.Action == RebalanceNoActionNeeded || !wfm.Understaffed || d.Partial || d.ProposedHeads < 1 {
		t.Fatalf("assign_labor on %+v %+v: %+v", wes, wfm, d)
	}
	if want := max(wfm.PlannedHeads-wfm.ActiveHeads, 1); d.ProposedHeads != want {
		t.Fatalf("proposed %d heads, planned-active floored at 1 is %d", d.ProposedHeads, want)
	}
}

// assertActionPreconditions: the two levers are never pulled on a guess.
func assertActionPreconditions(t *rapid.T, d Decision, wes *RebalanceSignal, wfm *StaffingSignal, fe *StuckTasksSignal) {
	switch d.RecommendedAction {
	case ActionReleaseNextWork:
		assertReleasePreconditions(t, d, wes, wfm, fe)
	case ActionAssignLabor:
		assertAssignPreconditions(t, d, wes, wfm)
	case FlowBalanceActionHold:
		if d.ProposedHeads != 0 {
			t.Fatalf("a hold carries %d heads", d.ProposedHeads)
		}
	default:
		t.Fatalf("action %q outside the closed set", d.RecommendedAction)
	}
}

// TestDecideOnlyActsOnCompleteEvidenceProp: whatever subset of the three signals is available, the decision is
// in the closed action set and the two levers are never pulled on a guess: release_next_work needs all three
// signals, a healthy backlog, no stuck task and a fully staffed path (so it is never Partial); assign_labor
// needs a flow problem confirmed by an understaffed path and proposes at least one head; heads only ever
// accompany assign_labor; a Partial decision is always a hold that lists exactly the missing signals.
func TestDecideOnlyActsOnCompleteEvidenceProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		wes, wfm, fe := propWes().Draw(t, "wes"), propWfm().Draw(t, "wfm"), propFe().Draw(t, "fe")
		d := Decide("p1", wes, wfm, fe)
		assertActionPreconditions(t, d, wes, wfm, fe)
		if missing := propMissing(wes, wfm, fe); d.Partial {
			if d.RecommendedAction != FlowBalanceActionHold || len(d.MissingSignals) == 0 || !slices.Equal(d.MissingSignals, missing) {
				t.Fatalf("a partial decision must be a hold naming what is missing: %+v (missing %v)", d, missing)
			}
		}
		if wes == nil && !d.Partial {
			t.Fatalf("without the anchor signal the decision must be partial: %+v", d)
		}
		if d.Rationale == "" || d.PathId != "p1" {
			t.Fatalf("a decision always explains itself: %+v", d)
		}
	})
}

// TestParseRebalanceActionIsClosedProp: exactly the three upstream actions parse; everything else is an error
// and yields no action (never a default).
func TestParseRebalanceActionIsClosedProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := rapid.OneOf(
			rapid.SampledFrom([]string{"NoActionNeeded", "ThrottleUpstream", "ReassignLabor", "noactionneeded", "ReassignLabor ", ""}),
			rapid.StringN(0, 10, -1),
		).Draw(t, "raw")
		got, err := ParseRebalanceAction(raw)
		known := raw == "NoActionNeeded" || raw == "ThrottleUpstream" || raw == "ReassignLabor"
		if known != (err == nil) || (known && string(got) != raw) || (!known && got != "") {
			t.Fatalf("ParseRebalanceAction(%q) = %q, %v", raw, got, err)
		}
	})
}

func propStaffing(id string) *rapid.Generator[PathStaffing] {
	return rapid.Custom(func(t *rapid.T) PathStaffing {
		planned := rapid.IntRange(0, 6).Draw(t, "planned")
		active := rapid.IntRange(0, 8).Draw(t, "active")
		return PathStaffing{PathId: id, PlannedHeads: planned, ActiveHeads: active, Understaffed: rapid.Bool().Draw(t, "understaffed")}
	})
}

func propReallocationInputs(t *rapid.T) (PathStaffing, map[string]PathStaffing, []ReallocationCandidate) {
	paths := []string{"p-a", "p-b", "p-c"}
	gap := propStaffing("target").Draw(t, "gap")
	status := map[string]PathStaffing{}
	for _, id := range append(paths, "target") {
		if rapid.Bool().Draw(t, "has-"+id) {
			status[id] = propStaffing(id).Draw(t, "status-"+id)
		}
	}
	cands := rapid.SliceOfN(rapid.Custom(func(t *rapid.T) ReallocationCandidate {
		return ReallocationCandidate{
			AssociateId: rapid.SampledFrom([]string{"a1", "a2", "a3", "a4", "a5", "a6"}).Draw(t, "associate"),
			FromPathId:  rapid.SampledFrom(append([]string{"", "target", "p-unread"}, paths...)).Draw(t, "from"),
		}
	}), 0, 8).Draw(t, "candidates")
	return gap, status, cands
}

// assertMoveOrigins: every stated origin has a reading, is not understaffed, is above plan, and no origin gives
// up more heads than its surplus; ranks are contiguous, one move per associate, all to the target.
func assertMoveOrigins(t *rapid.T, moves []ReallocationMove, status map[string]PathStaffing) {
	used, seen := map[string]int{}, map[string]bool{}
	for i, m := range moves {
		if m.Rank != i+1 || m.ToPathId != "target" || seen[m.AssociateId] || len(m.Evidence) == 0 || m.NextCheck == "" {
			t.Fatalf("move %d malformed: %+v", i, m)
		}
		seen[m.AssociateId] = true
		if m.FromPathId == "" {
			continue
		}
		st, ok := status[m.FromPathId]
		if !ok || m.FromPathId == "target" || st.Understaffed || st.ActiveHeads <= st.PlannedHeads {
			t.Fatalf("move %+v from an origin that cannot give a head up: %+v (known %v)", m, st, ok)
		}
		if used[m.FromPathId]++; used[m.FromPathId] > st.ActiveHeads-st.PlannedHeads {
			t.Fatalf("origin %s gave up %d heads with a surplus of %d", m.FromPathId, used[m.FromPathId], st.ActiveHeads-st.PlannedHeads)
		}
	}
}

// movesRankedBestFirst: stated origin first, bigger surplus first, then associate id.
func movesRankedBestFirst(moves []ReallocationMove, status map[string]PathStaffing) bool {
	key := func(m ReallocationMove) (stated bool, surplus int) {
		if m.FromPathId == "" {
			return false, 0
		}
		return true, status[m.FromPathId].ActiveHeads - status[m.FromPathId].PlannedHeads
	}
	return sort.SliceIsSorted(moves, func(i, j int) bool {
		si, pi := key(moves[i])
		sj, pj := key(moves[j])
		if si != sj {
			return si
		}
		if pi != pj {
			return pi > pj
		}
		return moves[i].AssociateId < moves[j].AssociateId
	})
}

// TestLaborReallocationProposalsRespectTheSurplusRulesProp: for any gap, origin readings and candidate list the
// ranked moves obey the documented rules: none unless the target is reported understaffed and short; at most
// min(shortfall, 3); contiguous ranks; one move per associate; every move goes to the target; a stated origin
// has a reading, is not understaffed and is above plan, and no origin gives up more heads than its surplus; the
// order is stated-origin first, bigger surplus first, then associate id; every candidate ends up in exactly one
// of moves or skipped (once the target qualifies).
func TestLaborReallocationProposalsRespectTheSurplusRulesProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		gap, status, cands := propReallocationInputs(t)
		res := ProposeLaborReallocation(gap, status, cands, ReallocationScope{SiteCode: "S", ShiftId: "sh"})
		if !gap.Understaffed || gap.ActiveHeads >= gap.PlannedHeads {
			if len(res.Moves) != 0 || len(res.Skipped) != 0 {
				t.Fatalf("no proposal expected for %+v: %+v", gap, res)
			}
			return
		}
		if limit := min(gap.PlannedHeads-gap.ActiveHeads, MaxReallocationMoves); len(res.Moves) > limit {
			t.Fatalf("%d moves over the limit %d", len(res.Moves), limit)
		}
		if len(res.Moves)+len(res.Skipped) != len(cands) {
			t.Fatalf("%d moves + %d skipped for %d candidates", len(res.Moves), len(res.Skipped), len(cands))
		}
		assertMoveOrigins(t, res.Moves, status)
		if !movesRankedBestFirst(res.Moves, status) {
			t.Fatalf("moves are not ranked best first: %+v", res.Moves)
		}
	})
}
