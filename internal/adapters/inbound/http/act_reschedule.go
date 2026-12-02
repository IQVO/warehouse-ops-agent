package http

import (
	nethttp "net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
)

// The reschedule act slice routes (ADR 0035, act slice #3) -- the third and
// last pair of POST routes on this agent:
//
//	POST /yard-dock/reschedule/proposals                         {siteId, appointmentId?}
//	POST /yard-dock/reschedule/proposals/{proposalId}/approvals  {token, approvedBy}
//
// Propose writes nothing: it chooses ONE at-risk appointment and the next
// valid slot on its own door from dock-scheduling's reads and returns it with
// one short-lived confirmation token bound to that exact change. Approve is
// the single write: it delegates ONE reschedule to dock-scheduling. Exactly as
// for ADR 0027 and ADR 0029 the routes are REST-only (never MCP tools, never
// reachable by the LLM) and share their transport protections (strict
// application/json, bounded body, unknown fields rejected, GET/OPTIONS-only
// CORS) and the Idempotency-Key of ADR 0030.

const rescheduleNotConfigured = "appointment reschedule not configured (DOCK_SCHEDULING_A2A_URL unset)"

type rescheduleProposeRequest struct {
	SiteId        string `json:"siteId"`
	AppointmentId string `json:"appointmentId"`
}

type rescheduleApproveRequest struct {
	Token      string `json:"token"`
	ApprovedBy string `json:"approvedBy"`
}

type rescheduleAppointmentDTO struct {
	AppointmentId string `json:"appointmentId"`
	DoorCode      string `json:"doorCode"`
	Version       int    `json:"version"`
	WindowStart   string `json:"windowStart"`
	WindowEnd     string `json:"windowEnd"`
	AtRiskCause   string `json:"atRiskCause"`
}

type rescheduleSlotDTO struct {
	DoorCode    string `json:"doorCode"`
	WindowStart string `json:"windowStart"`
	WindowEnd   string `json:"windowEnd"`
}

type rescheduleSkippedDTO struct {
	AppointmentId string `json:"appointmentId"`
	Reason        string `json:"reason"`
}

type rescheduleProposalDTO struct {
	ProposalId   string                   `json:"proposalId"`
	Token        string                   `json:"token"`
	ExpiresAt    string                   `json:"expiresAt"`
	SiteId       string                   `json:"siteId"`
	Appointment  rescheduleAppointmentDTO `json:"appointment"`
	ProposedSlot rescheduleSlotDTO        `json:"proposedSlot"`
	Trailers     []yardDockTrailerDTO     `json:"trailers"`
	ReasonCodes  []string                 `json:"reasonCodes"`
	Evidence     []yardDockEvidenceDTO    `json:"evidence"`
	NextCheck    string                   `json:"nextCheck"`
	Skipped      []rescheduleSkippedDTO   `json:"skipped"`
}

type rescheduleOutcomeDTO struct {
	ProposalId    string `json:"proposalId"`
	AppointmentId string `json:"appointmentId"`
	DoorCode      string `json:"doorCode"`
	WindowStart   string `json:"windowStart"`
	WindowEnd     string `json:"windowEnd"`
	State         string `json:"state"`
	Version       int64  `json:"version"`
	Replayed      bool   `json:"replayed"`
	ApprovedBy    string `json:"approvedBy"`
	ExecutedAt    string `json:"executedAt"`
}

type yardDockEvidenceDTO struct {
	Tool    string `json:"tool"`
	Summary string `json:"summary"`
}

func toYardDockEvidenceDTOs(in []policy.YardDockEvidence) []yardDockEvidenceDTO {
	out := make([]yardDockEvidenceDTO, 0, len(in))
	for _, e := range in {
		out = append(out, yardDockEvidenceDTO{Tool: e.Tool, Summary: e.Summary})
	}
	return out
}

// postRescheduleProposal handles POST /yard-dock/reschedule/proposals.
func (h *Handlers) postRescheduleProposal(w nethttp.ResponseWriter, r *nethttp.Request) {
	if h.AppointmentReschedule == nil {
		writeProblem(w, r, nethttp.StatusServiceUnavailable, rescheduleNotConfigured)
		return
	}
	var req rescheduleProposeRequest
	if !decodeActBody(w, r, &req) {
		return
	}
	p, err := h.AppointmentReschedule.Propose(r.Context(), usecases.RescheduleInput{SiteId: req.SiteId, AppointmentId: req.AppointmentId})
	if err != nil {
		writeActErrorFor(w, r, err, "dock-scheduling")
		return
	}
	prop := p.Outlook.Proposal
	a := prop.Appointment
	out := rescheduleProposalDTO{
		ProposalId: p.ProposalId, Token: p.Token, ExpiresAt: instantUTC(p.ExpiresAt), SiteId: p.Outlook.SiteId,
		Appointment: rescheduleAppointmentDTO{
			AppointmentId: a.AppointmentId, DoorCode: a.DoorCode, Version: a.Version,
			WindowStart: instantUTC(a.WindowStart), WindowEnd: instantUTC(a.WindowEnd), AtRiskCause: a.Cause,
		},
		ProposedSlot: rescheduleSlotDTO{DoorCode: a.DoorCode, WindowStart: instantUTC(prop.Slot.WindowStart), WindowEnd: instantUTC(prop.Slot.WindowEnd)},
		Trailers:     toYardDockTrailerDTOs(a.Trailers),
		ReasonCodes:  prop.ReasonCodes,
		Evidence:     toYardDockEvidenceDTOs(prop.Evidence),
		NextCheck:    prop.NextCheck,
		Skipped:      make([]rescheduleSkippedDTO, 0, len(p.Outlook.Skipped)),
	}
	for _, s := range p.Outlook.Skipped {
		out.Skipped = append(out.Skipped, rescheduleSkippedDTO{AppointmentId: s.AppointmentId, Reason: s.Reason})
	}
	writeJSON(w, out)
}

// postRescheduleApproval handles
// POST /yard-dock/reschedule/proposals/{proposalId}/approvals.
func (h *Handlers) postRescheduleApproval(w nethttp.ResponseWriter, r *nethttp.Request) {
	if h.AppointmentReschedule == nil {
		writeProblem(w, r, nethttp.StatusServiceUnavailable, rescheduleNotConfigured)
		return
	}
	var req rescheduleApproveRequest
	if !decodeActBody(w, r, &req) {
		return
	}
	out, err := h.AppointmentReschedule.Approve(r.Context(), chi.URLParam(r, "proposalId"), req.Token, req.ApprovedBy)
	if err != nil {
		writeActErrorFor(w, r, err, "dock-scheduling")
		return
	}
	a := out.Appointment
	writeJSON(w, rescheduleOutcomeDTO{
		ProposalId: out.ProposalId, AppointmentId: a.AppointmentId, DoorCode: a.DoorCode,
		WindowStart: a.WindowStart.UTC().Format(time.RFC3339), WindowEnd: a.WindowEnd.UTC().Format(time.RFC3339),
		State: a.State, Version: a.Version, Replayed: a.Replayed, ApprovedBy: out.ApprovedBy, ExecutedAt: out.ExecutedAt.Format(time.RFC3339),
	})
}
