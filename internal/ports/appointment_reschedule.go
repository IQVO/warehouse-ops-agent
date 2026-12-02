package ports

import (
	"context"
	"errors"
	"time"
)

// RescheduleAppointmentRequest is one change delegated to dock-scheduling.
// IdempotencyKey is derived from the proposal id by the use case (the peer's
// write skill needs one and replays the stored answer for the same key and
// arguments); ProposalId, ApprovedBy and AgentId are the attribution the
// peer stamps into initiated_by (fleet contract G4); this agent always sets
// all of them.
type RescheduleAppointmentRequest struct {
	AppointmentId   string
	DoorCode        string
	WindowStart     time.Time
	WindowEnd       time.Time
	ExpectedVersion int64
	IdempotencyKey  string
	ProposalId      string
	ApprovedBy      string
	AgentId         string
}

// RescheduledAppointment is what dock-scheduling answered. Replayed is true
// when the answer is the stored one of an earlier call with the same
// idempotency key (nothing was written this time).
type RescheduledAppointment struct {
	AppointmentId string
	DoorCode      string
	WindowStart   time.Time
	WindowEnd     time.Time
	State         string
	Version       int64
	Replayed      bool
}

// AppointmentRescheduler is the third write port this agent holds (ADR 0035,
// act slice #3): ask dock-scheduling to move ONE BOOKED appointment to a
// window (and door). Like WorkReleaser and LaborAssigner it is a
// goal-shaped delegation, not a data write: dock-scheduling keeps every
// invariant (no overlap, hours, closures, flow, the carrier registry, the
// state machine, the optimistic version). The sole implementation is the A2A
// client in internal/adapters/outbound/a2a, and the zero-write arch test pins
// that nothing else declares RescheduleAppointment.
//
// Only the human-gated AppointmentReschedule use case may hold this port. It
// is never reachable from this agent's MCP server or from the LLM reasoner
// (asserted statically in internal/architecture/zerowrite).
type AppointmentRescheduler interface {
	RescheduleAppointment(ctx context.Context, req RescheduleAppointmentRequest) (RescheduledAppointment, error)
}

// Typed outcomes of a reschedule delegation. The adapter wraps the peer's
// answer onto these so the application layer never sees A2A.
var (
	// ErrRescheduleRejected: dock-scheduling refused the move on a domain
	// rule (a 409 or 422 problem: the door is booked or closed in that
	// window, the window is in the past, the carrier is suspended, ...).
	ErrRescheduleRejected = errors.New("ports: dock-scheduling rejected the reschedule")
	// ErrAppointmentChanged: the appointment changed after the proposal
	// was read (a 412 precondition-failed or a concurrent-update 409): a
	// human must look at the new state and ask again.
	ErrAppointmentChanged = errors.New("ports: the appointment changed since it was proposed")
	// ErrAppointmentNotFound: dock-scheduling does not know the
	// appointment or the door (a 404 problem).
	ErrAppointmentNotFound = errors.New("ports: dock-scheduling does not know the appointment or door")
	// ErrRescheduleInvalid: dock-scheduling refused the arguments (a 400
	// problem).
	ErrRescheduleInvalid = errors.New("ports: dock-scheduling refused the reschedule arguments")
	// ErrDockAgentUnreachable: the agent could not be reached or answered
	// off-contract; whether the move happened is unknown.
	ErrDockAgentUnreachable = errors.New("ports: dock-scheduling agent unreachable")
)
