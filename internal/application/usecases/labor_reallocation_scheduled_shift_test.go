package usecases_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The optional scheduledShiftId next to the legacy shiftId (ADR 0041): carried
// to the answer when the caller sent one, absent otherwise, validated like
// every caller-supplied id, and NEVER part of a workforce-management read (its
// get_staffing_gap does not accept it, so the staffing port has no such
// argument and the reads stay keyed by siteCode, shiftId and pathId).

const scheduledShiftV7 = "0194f3c2-7b1a-7c3e-8a5d-1234567890ab"

func TestOutlookEchoesTheScheduledShiftIdBesideTheLegacyShiftId(t *testing.T) {
	in := okInput()
	in.ScheduledShiftId = scheduledShiftV7
	got, err := newOutlook(t, okStaffing()).Execute(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.ScheduledShiftId != scheduledShiftV7 || got.ShiftId != "S1" {
		t.Fatalf("outlook shift ids = %q / %q, want %q beside S1", got.ScheduledShiftId, got.ShiftId, scheduledShiftV7)
	}
}

func TestOutlookWithoutAScheduledShiftIdHasNone(t *testing.T) {
	got, err := newOutlook(t, okStaffing()).Execute(context.Background(), okInput())
	if err != nil {
		t.Fatal(err)
	}
	if got.ScheduledShiftId != "" {
		t.Fatalf("a legacy-only question grew a scheduled shift id: %q", got.ScheduledShiftId)
	}
}

func TestOutlookReadsStayKeyedByTheLegacyShiftWhateverTheScheduledShift(t *testing.T) {
	legacy, withNew := okStaffing(), okStaffing()
	in := okInput()
	if _, err := newOutlook(t, legacy).Execute(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	in.ScheduledShiftId = scheduledShiftV7
	if _, err := newOutlook(t, withNew).Execute(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if strings.Join(legacy.sites, ",") != strings.Join(withNew.sites, ",") || strings.Join(legacy.asked, ",") != strings.Join(withNew.asked, ",") {
		t.Fatalf("the peer saw %v / %v with the new id but %v / %v without it", withNew.sites, withNew.asked, legacy.sites, legacy.asked)
	}
	for _, s := range withNew.sites {
		if strings.Contains(s, scheduledShiftV7) || !strings.HasSuffix(s, "/S1") {
			t.Fatalf("a staffing read carried %q: only the legacy shift id may reach workforce-management", s)
		}
	}
}

func TestProposeCarriesTheScheduledShiftIdAndStillMintsTheSameMoves(t *testing.T) {
	f := newReallocFixture(t)
	in := okInput()
	in.ScheduledShiftId = scheduledShiftV7
	got, err := f.uc.Propose(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if got.ScheduledShiftId != scheduledShiftV7 || got.ShiftId != "S1" || len(got.Proposals) != 1 {
		t.Fatalf("proposals = %+v", got)
	}
	plain, err := newReallocFixture(t).uc.Propose(context.Background(), okInput())
	if err != nil {
		t.Fatal(err)
	}
	if plain.ScheduledShiftId != "" || plain.Proposals[0].Move.AssociateId != got.Proposals[0].Move.AssociateId {
		t.Fatalf("legacy-only proposals = %+v", plain)
	}
}

func TestApproveDelegationNeverCarriesAShiftId(t *testing.T) {
	f := newReallocFixture(t)
	in := okInput()
	in.ScheduledShiftId = scheduledShiftV7
	got, err := f.uc.Propose(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	p := got.Proposals[0]
	if _, err := f.uc.Approve(context.Background(), p.ProposalId, p.Token, "supervisor-1"); err != nil {
		t.Fatal(err)
	}
	// assign_labor is told who, where and under which proposal; it states no
	// shift (workforce-management's pinned skill has no such argument).
	want := ports.AssignLaborRequest{AssociateId: p.Move.AssociateId, PathId: "pack", ProposalId: p.ProposalId, ApprovedBy: "supervisor-1", AgentId: usecases.LaborReallocationAgentId}
	if f.asg.last != want {
		t.Fatalf("delegation = %+v, want %+v", f.asg.last, want)
	}
}

func TestOutlookScheduledShiftIdIsValidatedLikeEveryCallerId(t *testing.T) {
	cases := map[string]string{
		"blank":            "  ",
		"padded":           " " + scheduledShiftV7,
		"control char":     "0194\nf3c2",
		"carriage return":  "0194\rf3c2",
		"over 128 runes":   strings.Repeat("x", 129),
		"tab inside":       "01\t94",
		"trailing newline": scheduledShiftV7 + "\n",
	}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			f := okStaffing()
			in := okInput()
			in.ScheduledShiftId = v
			_, err := newOutlook(t, f).Execute(context.Background(), in)
			if !errors.Is(err, usecases.ErrInvalidInput) || !strings.Contains(err.Error(), "scheduledShiftId") {
				t.Fatalf("err = %v, want ErrInvalidInput naming scheduledShiftId", err)
			}
			if len(f.asked) != 0 {
				t.Fatalf("upstream was called for an invalid scheduledShiftId: %v", f.asked)
			}
		})
	}
	// Opaque and bounded, not a UUID check: the id is minted elsewhere and a
	// 128-rune value is the largest this agent accepts, like every other id.
	for name, v := range map[string]string{"empty is absent": "", "any opaque id": "sched-7", "128 runes": strings.Repeat("é", 128)} {
		in := okInput()
		in.ScheduledShiftId = v
		if _, err := newOutlook(t, okStaffing()).Execute(context.Background(), in); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// opaqueIDs are ids the agent must hand back byte for byte: it never
// normalises, lower-cases or trims what it echoes (the id is minted elsewhere).
var opaqueIDs = []string{"Sched-AbC_123.Z/x", "Ünï-Çödé-é", "日本-シフト-😀", scheduledShiftV7}

func TestScheduledShiftIdEchoIsByteExactForMixedCaseAndMultibyteIds(t *testing.T) {
	for _, id := range opaqueIDs {
		in := okInput()
		in.ScheduledShiftId = id
		out, err := newOutlook(t, okStaffing()).Execute(context.Background(), in)
		if err != nil || out.ScheduledShiftId != id {
			t.Fatalf("outlook echo = %q (%v), want %q", out.ScheduledShiftId, err, id)
		}
		got, err := newReallocFixture(t).uc.Propose(context.Background(), in)
		if err != nil || got.ScheduledShiftId != id {
			t.Fatalf("proposals echo = %q (%v), want %q", got.ScheduledShiftId, err, id)
		}
	}
}
