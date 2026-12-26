package usecases

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/errdesc"

	"github.com/claudioed/warehouse-ops-agent/internal/application/logsanitize"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The reschedule READ side (ADR 0035, act slice #3).
//
// RescheduleOutlook chooses ONE at-risk appointment and the next valid slot
// on its own door, from dock-scheduling's reads only (list_at_risk_appointments
// for the choice and its rank, get_dock_calendar for the slot grid,
// get_door_availability for free time), applies the pure policy and answers
// the proposal WITHOUT a token, a proposal id or an expiry. It holds no
// signer and no write port: this is the only part of the slice the MCP server
// (propose_reschedule_appointment, authority L2) may hold, and the whole of
// the "shadow" stage of the rollout: with DOCK_SCHEDULING_A2A_URL unset the
// agent still says what it WOULD ask dock-scheduling to do, and logs it, so
// the proposals can be compared with what people did before the write is
// switched on. The act side (AppointmentReschedule) wraps it and is
// REST-only.

const (
	// MaxRescheduleCandidates bounds how many ranked at-risk appointments
	// one call examines (one get_door_availability read each). A per-call
	// work bound, not a business rule: the rest are reported as skipped.
	MaxRescheduleCandidates = 5
	// RescheduleSearchHorizon is how far ahead the door's free windows are
	// read (dock-scheduling answers at most 14 days).
	RescheduleSearchHorizon = 7 * 24 * time.Hour
	// maxAvailabilityMinutes is get_door_availability's own bound on the
	// optional minutes argument.
	maxAvailabilityMinutes = 240
)

// Sentinels the REST adapter maps onto statuses.
var (
	// ErrNoAtRiskAppointment: dock-scheduling lists no at-risk appointment
	// for the site, so there is nothing to propose.
	ErrNoAtRiskAppointment = errors.New("no at-risk appointment to reschedule")
	// ErrAppointmentNotAtRisk: the appointment the caller named is not in
	// dock-scheduling's at-risk list.
	ErrAppointmentNotAtRisk = errors.New("the appointment is not at risk")
	// ErrNoRescheduleSlot: none of the examined at-risk appointments has a
	// free slot on its door inside the search horizon.
	ErrNoRescheduleSlot = errors.New("no valid slot for any at-risk appointment")
	// ErrDockSchedulingNotConfigured: dock-scheduling has no MCP endpoint.
	ErrDockSchedulingNotConfigured = errors.New("dock-scheduling is not configured")
)

// RescheduleInput is the caller's question. AppointmentId is optional: with
// it only that appointment is considered; without it the brief's ranking
// decides.
type RescheduleInput struct {
	SiteId        string
	AppointmentId string
}

// SkippedAppointment says why an examined at-risk appointment is not the
// proposal.
type SkippedAppointment struct {
	AppointmentId string
	Reason        string
}

// ProposedReschedule is the chosen appointment, its new window on the same
// door and what the choice rests on.
type ProposedReschedule struct {
	Appointment policy.AtRiskItem
	Slot        policy.SlotChoice
	ReasonCodes []string
	Evidence    []policy.YardDockEvidence
	NextCheck   string
}

// RescheduleOutlookResult is the proposal plus the examined appointments it
// passed over.
type RescheduleOutlookResult struct {
	SiteId      string
	GeneratedAt time.Time
	Proposal    ProposedReschedule
	Skipped     []SkippedAppointment
}

// RescheduleOutlookReader is the slice of RescheduleOutlook the act use case
// needs.
type RescheduleOutlookReader interface {
	Execute(ctx context.Context, in RescheduleInput) (RescheduleOutlookResult, error)
}

// RescheduleOutlook is the read-only reschedule view.
type RescheduleOutlook struct {
	dock   ports.DockSchedulingClient
	brief  *YardDockBrief
	logger *slog.Logger
	now    func() time.Time
}

// NewRescheduleOutlook builds the read side over the brief, which must hold
// the dock-scheduling port (the proposal is made from dock reads only). A nil
// logger or clock take the defaults.
func NewRescheduleOutlook(brief *YardDockBrief, logger *slog.Logger, now func() time.Time) (*RescheduleOutlook, error) {
	if brief == nil || brief.Dock == nil {
		return nil, ErrDockSchedulingNotConfigured
	}
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &RescheduleOutlook{dock: brief.Dock, brief: brief, logger: logger, now: now}, nil
}

// Execute validates the input, ranks the at-risk appointments with the brief
// and returns the first one that has a valid slot.
func (uc *RescheduleOutlook) Execute(ctx context.Context, in RescheduleInput) (RescheduleOutlookResult, error) {
	if err := validateReallocationID("siteId", in.SiteId, true); err != nil {
		return RescheduleOutlookResult{}, err
	}
	if err := validateReallocationID("appointmentId", in.AppointmentId, false); err != nil {
		return RescheduleOutlookResult{}, err
	}
	now := uc.now()
	items, err := uc.brief.atRiskRanked(ctx, in.SiteId, now)
	if err != nil {
		return RescheduleOutlookResult{}, err
	}
	if in.AppointmentId != "" {
		items = only(items, in.AppointmentId)
		if len(items) == 0 {
			return RescheduleOutlookResult{}, fmt.Errorf("%w: %q is not in dock-scheduling's at-risk list for %q", ErrAppointmentNotAtRisk, in.AppointmentId, in.SiteId)
		}
	}
	if len(items) == 0 {
		return RescheduleOutlookResult{}, fmt.Errorf("%w: dock-scheduling lists none for %q", ErrNoAtRiskAppointment, in.SiteId)
	}
	cal, err := uc.dock.GetDockCalendar(ctx, in.SiteId)
	if err != nil {
		return RescheduleOutlookResult{}, fmt.Errorf("reschedule: reading the dock calendar of %q: %w", in.SiteId, err)
	}
	res := RescheduleOutlookResult{SiteId: in.SiteId, GeneratedAt: now}
	for i, item := range items {
		if i >= MaxRescheduleCandidates {
			res.Skipped = append(res.Skipped, SkippedAppointment{AppointmentId: item.AppointmentId, Reason: policy.SkipCandidateLimitReached})
			continue
		}
		slot, skip := uc.slotFor(ctx, item, cal, now)
		if skip != "" {
			res.Skipped = append(res.Skipped, SkippedAppointment{AppointmentId: item.AppointmentId, Reason: skip})
			continue
		}
		a := atRiskReadingOf(item)
		res.Proposal = ProposedReschedule{
			Appointment: item, Slot: slot,
			ReasonCodes: policy.RescheduleReasonCodes(a),
			Evidence:    policy.RescheduleEvidence(a, slot),
			NextCheck:   policy.RescheduleNextCheck(a, slot),
		}
		// The skipped list ends at the proposal: later candidates were not examined.
		uc.logger.InfoContext(ctx, "yard-dock: reschedule proposal computed",
			"siteId", logsanitize.Sanitize(in.SiteId), "appointmentId", logsanitize.Sanitize(item.AppointmentId),
			"doorCode", logsanitize.Sanitize(item.DoorCode), "windowStart", slot.WindowStart, "windowEnd", slot.WindowEnd, "skipped", len(res.Skipped))
		return res, nil
	}
	return RescheduleOutlookResult{}, fmt.Errorf("%w: %d examined, none with a free slot of its length inside %s", ErrNoRescheduleSlot, len(res.Skipped), RescheduleSearchHorizon)
}

// slotFor reads the door's free windows and applies the policy for one
// candidate.
func (uc *RescheduleOutlook) slotFor(ctx context.Context, item policy.AtRiskItem, cal ports.DockCalendar, now time.Time) (policy.SlotChoice, string) {
	minutes := int(item.WindowEnd.Sub(item.WindowStart) / time.Minute)
	if minutes > maxAvailabilityMinutes || minutes < 1 {
		minutes = 0 // omitted: the site's own granularity applies; the policy fits the length itself
	}
	av, err := uc.dock.GetDoorAvailability(ctx, item.DoorCode, now, now.Add(RescheduleSearchHorizon), minutes)
	if err != nil {
		uc.logger.WarnContext(ctx, "yard-dock: door availability unavailable", "appointmentId", logsanitize.Sanitize(item.AppointmentId), "doorCode", logsanitize.Sanitize(item.DoorCode), "error", errdesc.Describe(err))
		return policy.SlotChoice{}, policy.SkipAvailabilityUnavailable
	}
	free := make([]policy.FreeSpan, 0, len(av.FreeWindows))
	for _, w := range av.FreeWindows {
		free = append(free, policy.FreeSpan{Start: w.Start, End: w.End})
	}
	return policy.NextValidSlot(policy.RescheduleInput{
		Now: now, GranularityMinutes: cal.Settings.SlotGranularityMinutes,
		Appointment: atRiskReadingOf(item), Free: free,
	})
}

// atRiskReadingOf turns a ranked item back into the reading the slot policy
// decides from. A ranked at-risk item is BOOKED and not arrived by
// construction (list_at_risk_appointments lists BOOKED only); an arrival the
// dock recorded is re-checked by dock-scheduling itself when the move is asked.
func atRiskReadingOf(i policy.AtRiskItem) policy.AtRiskAppointment {
	return policy.AtRiskAppointment{
		AppointmentId: i.AppointmentId, DoorCode: i.DoorCode, Direction: i.Direction, CarrierSCAC: i.CarrierSCAC,
		State: "BOOKED", AtRiskCause: i.Cause, Version: i.Version, WindowStart: i.WindowStart, WindowEnd: i.WindowEnd,
		ETAAt: i.ETAAt, CheckedIn: i.CheckedIn,
	}
}

func only(items []policy.AtRiskItem, id string) []policy.AtRiskItem {
	for _, i := range items {
		if i.AppointmentId == id {
			return []policy.AtRiskItem{i}
		}
	}
	return nil
}
