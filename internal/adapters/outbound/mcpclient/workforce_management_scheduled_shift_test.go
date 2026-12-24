package mcpclient

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
)

// workforce-management's published get_staffing_gap has no scheduledShiftId
// (its origin/develop tool takes siteCode, buildingId, shiftId, pathId and the
// SDK serves that closed schema), so the agent must keep reading by shiftId
// while it echoes the optional scheduledShiftId of its own caller (ADR 0041).
// The stand-in enforces the argument set MIRRORED from the peer (tools.go on its
// develop; workforce_management_mirror_drift_test.go watches the mirror) exactly as the real peer does
// until its own change merges: an unknown optional argument is refused.

const peerScheduledShift = "0194f3c2-7b1a-7c3e-8a5d-1234567890ab"

func TestWorkforceManagement_StandInRefusesAnArgumentOutsideTheMirroredSet(t *testing.T) {
	up := newWorkforceUpstream(t)
	c := NewWorkforceManagement(Config{Endpoint: up.URL, Timeout: 5 * time.Second})
	var out staffingGapOutput
	err := c.session.callTool(context.Background(), "get_staffing_gap", map[string]any{
		"siteCode": "WH1", "shiftId": "S1", "pathId": "pack", "scheduledShiftId": peerScheduledShift,
	}, &out)
	if err == nil {
		t.Fatal("the mirrored peer schema is closed: scheduledShiftId must be refused, or this stand-in no longer proves the client never sends it")
	}
	if len(up.seen()) != 0 {
		t.Fatalf("the refused call reached the handler: %v", up.seen())
	}
}

func TestWorkforceManagement_ReallocationReadsNeverForwardTheScheduledShiftId(t *testing.T) {
	up := newWorkforceUpstream(t)
	outlook, err := usecases.NewLaborReallocationOutlook(NewWorkforceManagement(Config{Endpoint: up.URL, Timeout: 5 * time.Second}))
	if err != nil {
		t.Fatal(err)
	}
	in := usecases.LaborReallocationInput{
		SiteCode: "WH1", ShiftId: "S1", ScheduledShiftId: peerScheduledShift, ToPathId: "pack",
		Candidates: []policy.ReallocationCandidate{{AssociateId: "a1", FromPathId: "pick"}},
	}
	got, err := outlook.Execute(context.Background(), in)
	if err != nil {
		t.Fatalf("the strict peer refused the agent's reads: %v", err)
	}
	if got.ScheduledShiftId != peerScheduledShift || got.ShiftId != "S1" {
		t.Fatalf("outlook shift ids = %q / %q", got.ScheduledShiftId, got.ShiftId)
	}
	calls := up.seen()
	if len(calls) != 2 {
		t.Fatalf("want the target and the origin read, got %v", calls)
	}
	for _, c := range calls {
		wantEq(t, "siteCode sent", c["siteCode"], any("WH1"))
		wantEq(t, "shiftId sent", c["shiftId"], any("S1"))
		for k, v := range c {
			if s, ok := v.(string); ok && strings.Contains(s, peerScheduledShift) {
				t.Fatalf("argument %q carried the scheduled shift id", k)
			}
		}
	}
}
