package policy

import (
	"testing"
	"time"
)

var rsNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

func at(h, m int) time.Time { return time.Date(2026, 12, 2, h, m, 0, 0, time.UTC) }

func booked(start, end time.Time) AtRiskAppointment {
	return AtRiskAppointment{AppointmentId: "appt-1", DoorCode: "D1", State: "BOOKED", WindowStart: start, WindowEnd: end, Version: 4, AtRiskCause: "LATE_ETA"}
}

func TestNextValidSlot_TakesTheEarliestFreeSlotThatFitsAfterTheETA(t *testing.T) {
	a := booked(at(13, 0), at(14, 0))
	eta := at(15, 10)
	a.ETAAt = &eta
	in := RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: a, Free: []FreeSpan{
		{Start: at(13, 0), End: at(16, 0)}, // 15:10 rounds up to 15:30; 15:30+60 min ends 16:30, past this span
		{Start: at(18, 0), End: at(20, 0)},
	}}
	got, skip := NextValidSlot(in)
	if skip != "" || !got.WindowStart.Equal(at(18, 0)) || !got.WindowEnd.Equal(at(19, 0)) {
		t.Fatalf("slot = %+v skip=%q, want 18:00..19:00", got, skip)
	}
}

func TestNextValidSlot_AlignsToTheSlotGranularityOfTheFreeSpan(t *testing.T) {
	a := booked(at(12, 0), at(13, 0))
	eta := at(12, 40)
	a.ETAAt = &eta
	got, skip := NextValidSlot(RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: a, Free: []FreeSpan{{Start: at(12, 0), End: at(18, 0)}}})
	if skip != "" || !got.WindowStart.Equal(at(13, 0)) || !got.WindowEnd.Equal(at(14, 0)) {
		t.Fatalf("slot = %+v skip=%q, want 13:00..14:00 (12:40 rounded up to the 30-minute grid)", got, skip)
	}
}

func TestNextValidSlot_NeverMovesEarlierThanNowOrTheOriginalStart(t *testing.T) {
	a := booked(at(15, 0), at(16, 0))
	a.AtRiskCause = "DOOR_REASSIGNED_OVERLAP" // no ETA
	got, skip := NextValidSlot(RescheduleInput{Now: rsNow, GranularityMinutes: 60, Appointment: a, Free: []FreeSpan{{Start: at(12, 0), End: at(23, 0)}}})
	// 15:00..16:00 is the window it already has, so the next on the grid.
	if skip != "" || !got.WindowStart.Equal(at(16, 0)) {
		t.Fatalf("slot = %+v skip=%q, want 16:00 (not before the original 15:00, not the same window)", got, skip)
	}
	// now later than the original start: now wins.
	late := booked(at(10, 0), at(11, 0))
	got, skip = NextValidSlot(RescheduleInput{Now: rsNow, GranularityMinutes: 60, Appointment: late, Free: []FreeSpan{{Start: at(8, 0), End: at(23, 0)}}})
	if skip != "" || !got.WindowStart.Equal(at(12, 0)) {
		t.Fatalf("slot = %+v skip=%q, want 12:00 (never in the past)", got, skip)
	}
}

func TestNextValidSlot_NeverReturnsTheCurrentWindow(t *testing.T) {
	a := booked(at(15, 0), at(16, 0))
	got, skip := NextValidSlot(RescheduleInput{Now: rsNow, GranularityMinutes: 60, Appointment: a, Free: []FreeSpan{{Start: at(15, 0), End: at(17, 0)}}})
	if skip != "" || !got.WindowStart.Equal(at(16, 0)) {
		t.Fatalf("slot = %+v skip=%q, want 16:00..17:00 (the identical window is no change)", got, skip)
	}
}

func TestNextValidSlot_MergesTouchingSpansBeforeFitting(t *testing.T) {
	a := booked(at(13, 0), at(15, 0)) // two hours
	eta := at(13, 30)
	a.ETAAt = &eta
	got, skip := NextValidSlot(RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: a, Free: []FreeSpan{
		{Start: at(14, 30), End: at(15, 30)}, {Start: at(13, 0), End: at(14, 0)}, {Start: at(14, 0), End: at(14, 30)},
	}})
	if skip != "" || !got.WindowStart.Equal(at(13, 30)) || !got.WindowEnd.Equal(at(15, 30)) {
		t.Fatalf("slot = %+v skip=%q, want 13:30..15:30 across three touching spans (unsorted input)", got, skip)
	}
}

func TestNextValidSlot_SkipReasons(t *testing.T) {
	good := booked(at(13, 0), at(14, 0))
	free := []FreeSpan{{Start: at(13, 0), End: at(20, 0)}}
	arrived := good
	arrived.CheckedIn = true
	cancelled := good
	cancelled.State = "CANCELLED"
	inverted := booked(at(14, 0), at(13, 0))
	for name, tc := range map[string]struct {
		in   RescheduleInput
		want string
	}{
		"already arrived":  {RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: arrived, Free: free}, SkipAlreadyArrived},
		"not booked":       {RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: cancelled, Free: free}, SkipNotBooked},
		"invalid window":   {RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: inverted, Free: free}, SkipInvalidWindow},
		"no free span":     {RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: good}, SkipNoFreeSlot},
		"span too short":   {RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: good, Free: []FreeSpan{{Start: at(13, 0), End: at(13, 30)}}}, SkipNoFreeSlot},
		"span in the past": {RescheduleInput{Now: rsNow, GranularityMinutes: 30, Appointment: good, Free: []FreeSpan{{Start: at(6, 0), End: at(9, 0)}}}, SkipNoFreeSlot},
	} {
		if _, skip := NextValidSlot(tc.in); skip != tc.want {
			t.Errorf("%s: skip = %q, want %q", name, skip, tc.want)
		}
	}
}

func TestNextValidSlot_ZeroGranularityNeedsNoAlignment(t *testing.T) {
	a := booked(at(12, 0), at(12, 30))
	eta := at(12, 7)
	a.ETAAt = &eta
	got, skip := NextValidSlot(RescheduleInput{Now: rsNow, Appointment: a, Free: []FreeSpan{{Start: at(12, 0), End: at(18, 0)}}})
	if skip != "" || !got.WindowStart.Equal(at(12, 7)) {
		t.Fatalf("slot = %+v skip=%q, want 12:07 (no grid known: none invented)", got, skip)
	}
}

func TestRescheduleEvidenceAndReasons(t *testing.T) {
	a := booked(at(13, 0), at(14, 0))
	eta := at(15, 10)
	a.ETAAt = &eta
	slot := SlotChoice{WindowStart: at(16, 0), WindowEnd: at(17, 0)}
	codes := RescheduleReasonCodes(a)
	if len(codes) != 2 || codes[0] != ReasonAppointmentAtRiskLateETA || codes[1] != ReasonNextFreeSlotSameDoor {
		t.Errorf("codes = %v", codes)
	}
	a.AtRiskCause = "DOOR_REASSIGNED_OVERLAP"
	if c := RescheduleReasonCodes(a); c[0] != ReasonAppointmentAtRiskDoorOverlap {
		t.Errorf("codes = %v", c)
	}
	a.AtRiskCause = "SOMETHING_NEW"
	if c := RescheduleReasonCodes(a); c[0] != ReasonAppointmentAtRisk {
		t.Errorf("an unknown cause must not be guessed: %v", c)
	}
	ev := RescheduleEvidence(a, slot)
	if len(ev) != 2 || ev[0].Tool != toolDockAtRisk || ev[1].Tool != "dock-scheduling get_door_availability" {
		t.Fatalf("evidence = %+v", ev)
	}
	if got := RescheduleNextCheck(a, slot); got == "" {
		t.Error("next check is empty")
	}
}
