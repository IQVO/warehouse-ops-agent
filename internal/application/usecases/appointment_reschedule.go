package usecases

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/errdesc"

	"github.com/claudioed/warehouse-ops-agent/internal/application/logsanitize"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The reschedule act slice (ADR 0035, act slice #3): the third and last
// human-gated write this agent performs.
//
//	Propose  -> runs the read-only outlook (one at-risk appointment, the next
//	            valid slot on its own door) and mints ONE confirmation token
//	            bound to that exact change (appointment, door, window, version
//	            read). Writes nothing.
//	Approve  -> verifies the token, checks it is the proposal named in the URL,
//	            consumes it (at most once) and delegates ONE reschedule to
//	            dock-scheduling through the AppointmentRescheduler port (A2A
//	            book_or_reschedule_appointment, operation=reschedule), stating
//	            who approved, which proposal, and an idempotency key derived
//	            from that proposal.
//
// Like ReleaseWork and LaborReallocation this use case is wired into the REST
// adapter only. It is never handed to the MCP server or the LLM reasoner
// (statically asserted in internal/architecture/zerowrite). The MCP tool
// propose_reschedule_appointment holds only the token-less RescheduleOutlook.

// YardDockAgentId is the agentId this agent states on every delegated
// reschedule (fleet contract G4); it is not caller-supplied.
const YardDockAgentId = "warehouse-ops-agent"

// rescheduleKeyPrefix makes the idempotency key sent to dock-scheduling
// readable in its logs and idempotency table; the rest is the proposal id.
const rescheduleKeyPrefix = "reschedule-"

// RescheduleIdempotencyKey is the idempotencyKey sent to dock-scheduling for
// a proposal: derived from the proposal id alone, so a retry of the SAME
// approval (same proposal) can only ever replay, never change a second time.
func RescheduleIdempotencyKey(proposalId string) string { return rescheduleKeyPrefix + proposalId }

// RescheduleProposal is the one proposed change with its token. The token is
// the human's capability to approve exactly this change.
type RescheduleProposal struct {
	ProposalId string
	Token      string
	ExpiresAt  time.Time
	Outlook    RescheduleOutlookResult
	// ExpectedVersion is the appointment version the proposal was read at
	// and the token binds.
	ExpectedVersion int64
}

// RescheduleOutcome is what Approve returns on success.
type RescheduleOutcome struct {
	ProposalId  string
	Appointment ports.RescheduledAppointment
	ApprovedBy  string
	ExecutedAt  time.Time
}

// AppointmentReschedule implements the propose -> approve -> execute flow.
type AppointmentReschedule struct {
	outlook     RescheduleOutlookReader
	signer      *approval.Signer
	rescheduler ports.AppointmentRescheduler
	logger      *slog.Logger
	now         func() time.Time

	mu   sync.Mutex
	used map[string]time.Time // nonce -> token expiry (kept until then)
}

// NewAppointmentReschedule builds the use case. Every collaborator is
// required: a half-wired act slice must fail at construction, never at the
// first write.
func NewAppointmentReschedule(outlook RescheduleOutlookReader, signer *approval.Signer, rescheduler ports.AppointmentRescheduler, logger *slog.Logger, now func() time.Time) (*AppointmentReschedule, error) {
	if outlook == nil || signer == nil || rescheduler == nil {
		return nil, errors.New("appointment reschedule: outlook, signer and rescheduler are all required")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &AppointmentReschedule{outlook: outlook, signer: signer, rescheduler: rescheduler, logger: logger, now: now, used: map[string]time.Time{}}, nil
}

// Propose computes the one change and mints its token. It refuses (nothing
// for a human to confirm) when no at-risk appointment has a valid slot.
func (uc *AppointmentReschedule) Propose(ctx context.Context, in RescheduleInput) (RescheduleProposal, error) {
	o, err := uc.outlook.Execute(ctx, in)
	if err != nil {
		return RescheduleProposal{}, err
	}
	p := o.Proposal
	token, r, err := uc.signer.MintReschedule(p.Appointment.AppointmentId, p.Appointment.DoorCode, p.Slot.WindowStart, p.Slot.WindowEnd, int64(p.Appointment.Version))
	if err != nil {
		return RescheduleProposal{}, err
	}
	// The proposal shows the human exactly what the token binds (whole
	// seconds, UTC).
	o.Proposal.Slot.WindowStart, o.Proposal.Slot.WindowEnd = r.WindowStart, r.WindowEnd
	uc.logger.InfoContext(ctx, "act: appointment reschedule proposed",
		"proposalId", r.ProposalId(), "appointmentId", logsanitize.Sanitize(r.AppointmentId), "doorCode", logsanitize.Sanitize(r.DoorCode),
		"windowStart", r.WindowStart, "windowEnd", r.WindowEnd, "expectedVersion", r.ExpectedVersion, "expiresAt", r.ExpiresAt)
	return RescheduleProposal{ProposalId: r.ProposalId(), Token: token, ExpiresAt: r.ExpiresAt, Outlook: o, ExpectedVersion: r.ExpectedVersion}, nil
}

// Approve redeems a confirmation token and executes ONE reschedule. The token
// is consumed BEFORE the delegation: at-most-once beats at-least-once for a
// non-idempotent write, and an ambiguous failure (agent unreachable) is
// re-proposed by a human, never silently retried. A token that does not
// verify, or that names another proposal, never reaches the peer.
func (uc *AppointmentReschedule) Approve(ctx context.Context, proposalId, token, approvedBy string) (RescheduleOutcome, error) {
	if err := validateReallocationID("approvedBy", approvedBy, true); err != nil {
		return RescheduleOutcome{}, err
	}
	r, err := uc.signer.VerifyReschedule(token)
	if err != nil {
		return RescheduleOutcome{}, err
	}
	if r.ProposalId() != proposalId {
		return RescheduleOutcome{}, ErrProposalMismatch
	}
	if !uc.consume(r) {
		uc.logger.WarnContext(ctx, "act: appointment reschedule token replay refused", "proposalId", logsanitize.Sanitize(r.ProposalId()))
		return RescheduleOutcome{}, ErrTokenAlreadyUsed
	}
	// The delegation is a goal named after the proposal (see labor_reallocation.go).
	ctx = controlenvelope.WithContext(ctx, controlenvelope.New(r.ProposalId(), time.Now()))
	done, err := uc.rescheduler.RescheduleAppointment(ctx, ports.RescheduleAppointmentRequest{
		AppointmentId: r.AppointmentId, DoorCode: r.DoorCode, WindowStart: r.WindowStart, WindowEnd: r.WindowEnd, ExpectedVersion: r.ExpectedVersion,
		IdempotencyKey: RescheduleIdempotencyKey(r.ProposalId()), ProposalId: r.ProposalId(), ApprovedBy: approvedBy, AgentId: YardDockAgentId,
	})
	if err != nil {
		uc.logger.WarnContext(ctx, "act: reschedule_appointment delegation failed",
			"proposalId", logsanitize.Sanitize(r.ProposalId()), "appointmentId", logsanitize.Sanitize(r.AppointmentId),
			"approvedBy", logsanitize.Sanitize(approvedBy), "error", errdesc.Describe(err))
		return RescheduleOutcome{}, err
	}
	uc.logger.InfoContext(ctx, "act: appointment reschedule executed",
		"proposalId", logsanitize.Sanitize(r.ProposalId()), "appointmentId", logsanitize.Sanitize(done.AppointmentId),
		"doorCode", logsanitize.Sanitize(done.DoorCode), "version", done.Version, "replayed", done.Replayed, "approvedBy", logsanitize.Sanitize(approvedBy))
	return RescheduleOutcome{ProposalId: r.ProposalId(), Appointment: done, ApprovedBy: approvedBy, ExecutedAt: uc.now().UTC()}, nil
}

// consume marks the proposal's nonce used and reports whether this call won.
// Entries are pruned once their token could no longer verify anyway, so the
// set is bounded by the (short) token lifetime. The set is process-local:
// the agent runs one replica (ADR 0027).
func (uc *AppointmentReschedule) consume(r approval.Reschedule) bool {
	uc.mu.Lock()
	defer uc.mu.Unlock()
	now := uc.now()
	for n, exp := range uc.used {
		if !now.Before(exp) {
			delete(uc.used, n)
		}
	}
	if _, seen := uc.used[r.Nonce]; seen {
		return false
	}
	uc.used[r.Nonce] = r.ExpiresAt
	return true
}
