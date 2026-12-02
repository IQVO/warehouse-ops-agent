package mcp

import (
	"context"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
)

// --- get_yard_dock_brief (ADR 0035, authority L1) ---------------------------
//
// The ranked yard-and-dock brief of one site: appointments at risk with the
// door and the trailers involved, dwell outliers, and holds that block an
// open move. Read-only; every item carries the source tool and ids.

type yardDockBriefInput struct {
	SiteId string `json:"siteId" jsonschema:"the site code (the facility-layout siteCode, e.g. WH1) to brief"`
}

type yardDockSourceOutput struct {
	Tool string   `json:"tool"`
	IDs  []string `json:"ids"`
}

type yardDockTrailerOutput struct {
	TrailerId    string `json:"trailerId"`
	UnitNumber   string `json:"unitNumber,omitempty"`
	State        string `json:"state,omitempty"`
	LocationCode string `json:"locationCode,omitempty"`
	Hold         string `json:"hold,omitempty"`
}

type yardDockSectionOutput[T any] struct {
	Omitted  string   `json:"omitted,omitempty"`
	Complete bool     `json:"complete"`
	Notes    []string `json:"notes"`
	Count    int      `json:"count"`
	Items    []T      `json:"items"`
}

type yardDockAtRiskOutput struct {
	Rank                   int                     `json:"rank"`
	AppointmentId          string                  `json:"appointmentId"`
	DoorCode               string                  `json:"doorCode"`
	Direction              string                  `json:"direction,omitempty"`
	CarrierSCAC            string                  `json:"carrierScac,omitempty"`
	Cause                  string                  `json:"cause,omitempty"`
	Version                int                     `json:"version"`
	WindowStart            string                  `json:"windowStart"`
	WindowEnd              string                  `json:"windowEnd"`
	ETAAt                  string                  `json:"etaAt,omitempty"`
	MinutesPastWindowStart *int                    `json:"minutesPastWindowStart,omitempty"`
	Trailers               []yardDockTrailerOutput `json:"trailers"`
	Sources                []yardDockSourceOutput  `json:"sources"`
}

type yardDockDwellOutput struct {
	Rank             int                    `json:"rank"`
	Scope            string                 `json:"scope"`
	Kind             string                 `json:"kind"`
	TrailerId        string                 `json:"trailerId,omitempty"`
	UnitNumber       string                 `json:"unitNumber,omitempty"`
	LocationCode     string                 `json:"locationCode,omitempty"`
	DwellMinutes     int                    `json:"dwellMinutes"`
	ThresholdMinutes int                    `json:"thresholdMinutes"`
	ExcessMinutes    int                    `json:"excessMinutes"`
	Sources          []yardDockSourceOutput `json:"sources"`
}

type yardDockBlockedMoveOutput struct {
	Rank            int                    `json:"rank"`
	MoveId          string                 `json:"moveId"`
	MoveState       string                 `json:"moveState"`
	TrailerId       string                 `json:"trailerId"`
	UnitNumber      string                 `json:"unitNumber,omitempty"`
	Hold            string                 `json:"hold"`
	ReasonCode      string                 `json:"reasonCode"`
	DestinationCode string                 `json:"destinationCode,omitempty"`
	PriorityBand    int                    `json:"priorityBand"`
	DueBy           string                 `json:"dueBy,omitempty"`
	RequestedAt     string                 `json:"requestedAt,omitempty"`
	Sources         []yardDockSourceOutput `json:"sources"`
}

type yardDockBriefOutput struct {
	SiteId        string                                           `json:"siteId"`
	GeneratedAt   string                                           `json:"generatedAt"`
	AtRisk        yardDockSectionOutput[yardDockAtRiskOutput]      `json:"atRiskAppointments"`
	DwellOutliers yardDockSectionOutput[yardDockDwellOutput]       `json:"dwellOutliers"`
	BlockedMoves  yardDockSectionOutput[yardDockBlockedMoveOutput] `json:"blockedMoves"`
}

func (d Deps) getYardDockBrief(ctx context.Context, in yardDockBriefInput) (yardDockBriefOutput, error) {
	res, err := d.YardDockBrief.Execute(ctx, in.SiteId)
	if err != nil {
		return yardDockBriefOutput{}, err
	}
	return toYardDockBriefOutput(res), nil
}

func ydInstant(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func ydOptInstant(t *time.Time) string {
	if t == nil {
		return ""
	}
	return ydInstant(*t)
}

func ydSources(in []policy.YardDockSource) []yardDockSourceOutput {
	out := make([]yardDockSourceOutput, 0, len(in))
	for _, s := range in {
		out = append(out, yardDockSourceOutput{Tool: s.Tool, IDs: s.IDs})
	}
	return out
}

func ydTrailers(in []policy.InvolvedTrailer) []yardDockTrailerOutput {
	out := make([]yardDockTrailerOutput, 0, len(in))
	for _, t := range in {
		out = append(out, yardDockTrailerOutput{TrailerId: t.TrailerId, UnitNumber: t.UnitNumber, State: t.State, LocationCode: t.LocationCode, Hold: t.Hold})
	}
	return out
}

func ydSection[T any](s usecases.YardDockSection, items []T) yardDockSectionOutput[T] {
	notes := s.Notes
	if notes == nil {
		notes = []string{}
	}
	return yardDockSectionOutput[T]{Omitted: s.Omitted, Complete: s.Complete, Notes: notes, Count: len(items), Items: items}
}

func toYardDockBriefOutput(res usecases.YardDockBriefResult) yardDockBriefOutput {
	atRisk := make([]yardDockAtRiskOutput, 0, len(res.Brief.AtRisk))
	for _, a := range res.Brief.AtRisk {
		atRisk = append(atRisk, yardDockAtRiskOutput{
			Rank: a.Rank, AppointmentId: a.AppointmentId, DoorCode: a.DoorCode, Direction: a.Direction, CarrierSCAC: a.CarrierSCAC,
			Cause: a.Cause, Version: a.Version, WindowStart: ydInstant(a.WindowStart), WindowEnd: ydInstant(a.WindowEnd),
			ETAAt: ydOptInstant(a.ETAAt), MinutesPastWindowStart: a.MinutesPastWindowStart,
			Trailers: ydTrailers(a.Trailers), Sources: ydSources(a.Sources),
		})
	}
	dwell := make([]yardDockDwellOutput, 0, len(res.Brief.DwellOutliers))
	for _, d := range res.Brief.DwellOutliers {
		dwell = append(dwell, yardDockDwellOutput{
			Rank: d.Rank, Scope: d.Scope, Kind: d.Kind, TrailerId: d.TrailerId, UnitNumber: d.UnitNumber, LocationCode: d.LocationCode,
			DwellMinutes: d.DwellMinutes, ThresholdMinutes: d.ThresholdMinutes, ExcessMinutes: d.ExcessMinutes, Sources: ydSources(d.Sources),
		})
	}
	blocked := make([]yardDockBlockedMoveOutput, 0, len(res.Brief.BlockedMoves))
	for _, b := range res.Brief.BlockedMoves {
		blocked = append(blocked, yardDockBlockedMoveOutput{
			Rank: b.Rank, MoveId: b.MoveId, MoveState: b.MoveState, TrailerId: b.TrailerId, UnitNumber: b.UnitNumber, Hold: b.Hold,
			ReasonCode: b.ReasonCode, DestinationCode: b.DestinationCode, PriorityBand: b.PriorityBand, DueBy: ydOptInstant(b.DueBy),
			RequestedAt: ydInstant(b.RequestedAt), Sources: ydSources(b.Sources),
		})
	}
	return yardDockBriefOutput{
		SiteId: res.SiteId, GeneratedAt: ydInstant(res.GeneratedAt),
		AtRisk:        ydSection(res.AtRiskStatus, atRisk),
		DwellOutliers: ydSection(res.DwellOutliersStatus, dwell),
		BlockedMoves:  ydSection(res.BlockedMovesStatus, blocked),
	}
}

// --- propose_reschedule_appointment (ADR 0035, authority L2) -----------------
//
// The READ side of act slice #3: the one at-risk appointment this agent would
// ask dock-scheduling to move and the next valid slot on its own door. It
// carries NO confirmation token, proposal id or expiry and has no write path:
// the propose/approve routes are REST-only (a human act), and this server
// holds only the token-less usecases.RescheduleOutlook. With
// DOCK_SCHEDULING_A2A_URL unset this is the whole feature: the shadow stage,
// where proposals are computed and logged but nothing can be approved.

type proposeRescheduleInput struct {
	SiteId        string `json:"siteId" jsonschema:"the site code (the facility-layout siteCode, e.g. WH1) whose at-risk appointments to consider"`
	AppointmentId string `json:"appointmentId,omitempty" jsonschema:"optional: consider only this at-risk appointment (appt-<uuid>); omit to take the top-ranked one that has a valid slot"`
}

type rescheduleAppointmentOutput struct {
	AppointmentId string `json:"appointmentId"`
	DoorCode      string `json:"doorCode"`
	Version       int    `json:"version"`
	WindowStart   string `json:"windowStart"`
	WindowEnd     string `json:"windowEnd"`
	AtRiskCause   string `json:"atRiskCause,omitempty"`
}

type rescheduleSlotOutput struct {
	DoorCode    string `json:"doorCode"`
	WindowStart string `json:"windowStart"`
	WindowEnd   string `json:"windowEnd"`
}

type rescheduleEvidenceOutput struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
}

type rescheduleSkippedOutput struct {
	AppointmentId string `json:"appointmentId"`
	Reason        string `json:"reason"`
}

type proposeRescheduleOutput struct {
	SiteId       string                      `json:"siteId"`
	Appointment  rescheduleAppointmentOutput `json:"appointment"`
	ProposedSlot rescheduleSlotOutput        `json:"proposedSlot"`
	Trailers     []yardDockTrailerOutput     `json:"trailers"`
	ReasonCodes  []string                    `json:"reasonCodes"`
	Evidence     []rescheduleEvidenceOutput  `json:"evidence"`
	NextCheck    string                      `json:"nextCheck"`
	Skipped      []rescheduleSkippedOutput   `json:"skipped"`
	// Advisory restates the boundary of this tool for a model reading it.
	Advisory string `json:"advisory"`
}

const rescheduleAdvisory = "Recommendation only: this tool has no write path and issues no confirmation token. Moving the appointment is a separate, human-approved REST step this server does not offer; run the nextCheck first."

func (d Deps) proposeRescheduleAppointment(ctx context.Context, in proposeRescheduleInput) (proposeRescheduleOutput, error) {
	res, err := d.RescheduleOutlook.Execute(ctx, usecases.RescheduleInput{SiteId: in.SiteId, AppointmentId: in.AppointmentId})
	if err != nil {
		return proposeRescheduleOutput{}, err
	}
	p := res.Proposal
	a := p.Appointment
	out := proposeRescheduleOutput{
		SiteId: res.SiteId,
		Appointment: rescheduleAppointmentOutput{
			AppointmentId: a.AppointmentId, DoorCode: a.DoorCode, Version: a.Version,
			WindowStart: ydInstant(a.WindowStart), WindowEnd: ydInstant(a.WindowEnd), AtRiskCause: a.Cause,
		},
		ProposedSlot: rescheduleSlotOutput{DoorCode: a.DoorCode, WindowStart: ydInstant(p.Slot.WindowStart), WindowEnd: ydInstant(p.Slot.WindowEnd)},
		Trailers:     ydTrailers(a.Trailers),
		ReasonCodes:  p.ReasonCodes,
		Evidence:     make([]rescheduleEvidenceOutput, 0, len(p.Evidence)),
		NextCheck:    p.NextCheck,
		Skipped:      make([]rescheduleSkippedOutput, 0, len(res.Skipped)),
		Advisory:     rescheduleAdvisory,
	}
	for _, e := range p.Evidence {
		out.Evidence = append(out.Evidence, rescheduleEvidenceOutput{Tool: e.Tool, Summary: e.Summary})
	}
	for _, s := range res.Skipped {
		out.Skipped = append(out.Skipped, rescheduleSkippedOutput{AppointmentId: s.AppointmentId, Reason: s.Reason})
	}
	return out, nil
}
