// Package policy: the next valid slot of a rescheduled dock appointment
// (ADR 0035, act slice #3).
//
// NextValidSlot answers one question from three dock-scheduling readings: the
// at-risk appointment (list_at_risk_appointments / get_appointment), the
// door's free windows (get_door_availability) and the site's slot
// granularity (get_dock_calendar). The slot keeps the appointment's own
// length and its door, starts no earlier than now, the original window start
// and the carrier's reported ETA, sits on the site's slot grid, and lies
// wholly inside free time. It is never the window the appointment already
// has. dock-scheduling re-checks every one of these rules (and more: hours,
// closures, flow, carrier registry) when the move is asked of it; this is a
// proposal, not a booking.
//
// Pure values and functions only (no ports, no I/O, no clock).
package policy

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Reason codes of a reschedule proposal. Part of the published contract.
const (
	ReasonAppointmentAtRisk            = "appointment_at_risk"
	ReasonAppointmentAtRiskLateETA     = "appointment_at_risk_late_eta"
	ReasonAppointmentAtRiskDoorOverlap = "appointment_at_risk_door_overlap"
	ReasonNextFreeSlotSameDoor         = "next_free_slot_same_door"
)

// Why an at-risk appointment is not proposed. Reported, never silent.
const (
	SkipAlreadyArrived = "already_arrived"
	SkipNotBooked      = "not_booked"
	SkipInvalidWindow  = "invalid_window"
	SkipNoFreeSlot     = "no_free_slot_in_horizon"
	// SkipAvailabilityUnavailable is set by the use case when the door's
	// availability could not be read.
	SkipAvailabilityUnavailable = "availability_unavailable"
	// SkipCandidateLimitReached is set by the use case for an at-risk
	// appointment ranked below the per-call examination bound.
	SkipCandidateLimitReached = "candidate_limit_reached"
)

// at-risk causes dock-scheduling publishes (list_at_risk_appointments).
const (
	causeLateETA     = "LATE_ETA"
	causeDoorOverlap = "DOOR_REASSIGNED_OVERLAP"
)

// FreeSpan is one free window of a door, as returned.
type FreeSpan struct {
	Start time.Time
	End   time.Time
}

// SlotChoice is a proposed window on the appointment's own door.
type SlotChoice struct {
	WindowStart time.Time
	WindowEnd   time.Time
}

// RescheduleInput is the readings NextValidSlot decides from. A
// GranularityMinutes of 0 means the grid is unknown: no alignment is applied
// (none is invented).
type RescheduleInput struct {
	Now                time.Time
	GranularityMinutes int
	Appointment        AtRiskAppointment
	Free               []FreeSpan
}

// NextValidSlot returns the earliest valid slot, or a Skip* reason.
func NextValidSlot(in RescheduleInput) (SlotChoice, string) {
	a := in.Appointment
	switch {
	case a.CheckedIn:
		return SlotChoice{}, SkipAlreadyArrived
	case a.State != "" && a.State != "BOOKED":
		return SlotChoice{}, SkipNotBooked
	}
	dur := a.WindowEnd.Sub(a.WindowStart)
	if dur <= 0 {
		return SlotChoice{}, SkipInvalidWindow
	}
	earliest := latest(in.Now, a.WindowStart)
	if a.ETAAt != nil {
		earliest = latest(earliest, *a.ETAAt)
	}
	step := time.Minute
	if in.GranularityMinutes > 0 {
		step = time.Duration(in.GranularityMinutes) * time.Minute
	}
	for _, span := range mergeSpans(in.Free) {
		for s := firstOnGrid(span.Start, earliest, in.GranularityMinutes, step); !s.Add(dur).After(span.End); s = s.Add(step) {
			if s.Equal(a.WindowStart) && s.Add(dur).Equal(a.WindowEnd) {
				continue // no change is not a reschedule
			}
			return SlotChoice{WindowStart: s, WindowEnd: s.Add(dur)}, ""
		}
	}
	return SlotChoice{}, SkipNoFreeSlot
}

func latest(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// firstOnGrid is the first instant >= earliest and >= spanStart that sits on
// the span's own grid (spanStart + k*step). Without a grid it is just the
// later of the two.
func firstOnGrid(spanStart, earliest time.Time, granularityMinutes int, step time.Duration) time.Time {
	s := latest(spanStart, earliest)
	if granularityMinutes <= 0 {
		return s
	}
	if rem := s.Sub(spanStart) % step; rem > 0 {
		s = s.Add(step - rem)
	}
	return s
}

// mergeSpans sorts the free spans and joins those that touch or overlap, so
// a slot may cross the seam of two adjacent free windows.
func mergeSpans(in []FreeSpan) []FreeSpan {
	spans := slices.Clone(in)
	slices.SortFunc(spans, func(a, b FreeSpan) int {
		return cmp.Or(a.Start.Compare(b.Start), a.End.Compare(b.End))
	})
	var out []FreeSpan
	for _, s := range spans {
		if !s.End.After(s.Start) {
			continue
		}
		if n := len(out); n > 0 && !s.Start.After(out[n-1].End) {
			if s.End.After(out[n-1].End) {
				out[n-1].End = s.End
			}
			continue
		}
		out = append(out, s)
	}
	return out
}

// RescheduleReasonCodes names why the appointment is proposed, from its
// cause as dock-scheduling published it. An unknown cause is not guessed.
func RescheduleReasonCodes(a AtRiskAppointment) []string {
	first := ReasonAppointmentAtRisk
	switch a.AtRiskCause {
	case causeLateETA:
		first = ReasonAppointmentAtRiskLateETA
	case causeDoorOverlap:
		first = ReasonAppointmentAtRiskDoorOverlap
	}
	return []string{first, ReasonNextFreeSlotSameDoor}
}

// RescheduleEvidence is the readings a proposal rests on, verbatim.
func RescheduleEvidence(a AtRiskAppointment, slot SlotChoice) []YardDockEvidence {
	atRisk := fmt.Sprintf("appointment %s on door %s %s..%s version %d is at risk (%s)",
		a.AppointmentId, a.DoorCode, a.WindowStart.UTC().Format(time.RFC3339), a.WindowEnd.UTC().Format(time.RFC3339), a.Version, a.AtRiskCause)
	if a.ETAAt != nil {
		atRisk += "; carrier ETA " + a.ETAAt.UTC().Format(time.RFC3339)
	}
	return []YardDockEvidence{
		{Tool: toolDockAtRisk, Summary: atRisk},
		{Tool: toolDockAvailability, Summary: fmt.Sprintf("door %s is free %s..%s", a.DoorCode, slot.WindowStart.UTC().Format(time.RFC3339), slot.WindowEnd.UTC().Format(time.RFC3339))},
	}
}

// YardDockEvidence is one reading a proposal rests on.
type YardDockEvidence struct {
	Tool    string
	Summary string
}

const toolDockAvailability = "dock-scheduling get_door_availability"

// RescheduleNextCheck names the read-only check an operator can make before
// approving.
func RescheduleNextCheck(a AtRiskAppointment, slot SlotChoice) string {
	return fmt.Sprintf("Read-only: call dock-scheduling get_appointment (appointmentId=%s) and confirm it is still BOOKED at version %d, then get_door_availability (doorCode=%s, from=%s, to=%s) and confirm the window is still free. Approving asks dock-scheduling to move it; it refuses if the appointment changed meanwhile",
		a.AppointmentId, a.Version, a.DoorCode, slot.WindowStart.UTC().Format(time.RFC3339), slot.WindowEnd.UTC().Format(time.RFC3339))
}
