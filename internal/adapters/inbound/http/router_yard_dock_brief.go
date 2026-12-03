package http

import (
	"errors"
	nethttp "net/http"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
)

// getYardDockBrief handles GET /yard-dock-brief?siteId= (ADR 0035): the
// ranked read-side brief of one site from dock-scheduling's at-risk
// appointments and yard-management's board, policy, dwell report and open
// moves. Each section carries its own omitted reason and complete flag; both
// upstreams being unreachable is a 502 and neither being configured is a 503
// -- same convention as every optional route here.
func (h *Handlers) getYardDockBrief(w nethttp.ResponseWriter, r *nethttp.Request) {
	if h.YardDockBrief == nil {
		writeProblem(w, r, nethttp.StatusServiceUnavailable, "yard-dock brief not configured (DOCK_SCHEDULING_MCP_ENDPOINT and YARD_MANAGEMENT_MCP_ENDPOINT unset)")
		return
	}
	res, err := h.YardDockBrief.Execute(r.Context(), r.URL.Query().Get("siteId"))
	if err != nil {
		switch {
		case errors.Is(err, usecases.ErrYardDockNotConfigured):
			writeProblem(w, r, nethttp.StatusServiceUnavailable, "yard-dock brief not configured (DOCK_SCHEDULING_MCP_ENDPOINT and YARD_MANAGEMENT_MCP_ENDPOINT unset)")
		case errors.Is(err, usecases.ErrInvalidInput):
			writeProblem(w, r, nethttp.StatusBadRequest, callerDetail(err))
		default:
			writeProblem(w, r, nethttp.StatusBadGateway, upstreamDetail("dock-scheduling and yard-management", err))
		}
		return
	}
	writeJSON(w, toYardDockBriefDTO(res))
}

type yardDockSourceDTO struct {
	Tool string   `json:"tool"`
	IDs  []string `json:"ids"`
}

type yardDockTrailerDTO struct {
	TrailerId    string `json:"trailerId"`
	UnitNumber   string `json:"unitNumber,omitempty"`
	State        string `json:"state,omitempty"`
	LocationCode string `json:"locationCode,omitempty"`
	Hold         string `json:"hold,omitempty"`
}

type yardDockSectionDTO[T any] struct {
	Omitted  string   `json:"omitted,omitempty"`
	Complete bool     `json:"complete"`
	Notes    []string `json:"notes"`
	Count    int      `json:"count"`
	Items    []T      `json:"items"`
}

type yardDockAtRiskDTO struct {
	Rank                   int                  `json:"rank"`
	AppointmentId          string               `json:"appointmentId"`
	DoorCode               string               `json:"doorCode"`
	Direction              string               `json:"direction,omitempty"`
	CarrierSCAC            string               `json:"carrierScac,omitempty"`
	Cause                  string               `json:"cause,omitempty"`
	Version                int                  `json:"version"`
	WindowStart            string               `json:"windowStart"`
	WindowEnd              string               `json:"windowEnd"`
	ETAAt                  string               `json:"etaAt,omitempty"`
	MinutesPastWindowStart *int                 `json:"minutesPastWindowStart,omitempty"`
	Trailers               []yardDockTrailerDTO `json:"trailers"`
	Sources                []yardDockSourceDTO  `json:"sources"`
}

type yardDockDwellDTO struct {
	Rank             int                 `json:"rank"`
	Scope            string              `json:"scope"`
	Kind             string              `json:"kind"`
	TrailerId        string              `json:"trailerId,omitempty"`
	UnitNumber       string              `json:"unitNumber,omitempty"`
	LocationCode     string              `json:"locationCode,omitempty"`
	DwellMinutes     int                 `json:"dwellMinutes"`
	ThresholdMinutes int                 `json:"thresholdMinutes"`
	ExcessMinutes    int                 `json:"excessMinutes"`
	Sources          []yardDockSourceDTO `json:"sources"`
}

type yardDockBlockedMoveDTO struct {
	Rank            int                 `json:"rank"`
	MoveId          string              `json:"moveId"`
	MoveState       string              `json:"moveState"`
	TrailerId       string              `json:"trailerId"`
	UnitNumber      string              `json:"unitNumber,omitempty"`
	Hold            string              `json:"hold"`
	ReasonCode      string              `json:"reasonCode"`
	DestinationCode string              `json:"destinationCode,omitempty"`
	PriorityBand    int                 `json:"priorityBand"`
	DueBy           string              `json:"dueBy,omitempty"`
	RequestedAt     string              `json:"requestedAt,omitempty"`
	Sources         []yardDockSourceDTO `json:"sources"`
}

type yardDockBriefDTO struct {
	SiteId        string                                     `json:"siteId"`
	GeneratedAt   string                                     `json:"generatedAt"`
	AtRisk        yardDockSectionDTO[yardDockAtRiskDTO]      `json:"atRiskAppointments"`
	DwellOutliers yardDockSectionDTO[yardDockDwellDTO]       `json:"dwellOutliers"`
	BlockedMoves  yardDockSectionDTO[yardDockBlockedMoveDTO] `json:"blockedMoves"`
}

func toYardDockSourceDTOs(in []policy.YardDockSource) []yardDockSourceDTO {
	out := make([]yardDockSourceDTO, 0, len(in))
	for _, s := range in {
		out = append(out, yardDockSourceDTO{Tool: s.Tool, IDs: s.IDs})
	}
	return out
}

func toYardDockTrailerDTOs(in []policy.InvolvedTrailer) []yardDockTrailerDTO {
	out := make([]yardDockTrailerDTO, 0, len(in))
	for _, t := range in {
		out = append(out, yardDockTrailerDTO{TrailerId: t.TrailerId, UnitNumber: t.UnitNumber, State: t.State, LocationCode: t.LocationCode, Hold: t.Hold})
	}
	return out
}

func section[T any](s usecases.YardDockSection, items []T) yardDockSectionDTO[T] {
	notes := s.Notes
	if notes == nil {
		notes = []string{}
	}
	return yardDockSectionDTO[T]{Omitted: s.Omitted, Complete: s.Complete, Notes: notes, Count: len(items), Items: items}
}

func toYardDockBriefDTO(res usecases.YardDockBriefResult) yardDockBriefDTO {
	atRisk := make([]yardDockAtRiskDTO, 0, len(res.Brief.AtRisk))
	for _, a := range res.Brief.AtRisk {
		atRisk = append(atRisk, yardDockAtRiskDTO{
			Rank: a.Rank, AppointmentId: a.AppointmentId, DoorCode: a.DoorCode, Direction: a.Direction, CarrierSCAC: a.CarrierSCAC,
			Cause: a.Cause, Version: a.Version, WindowStart: instantUTC(a.WindowStart), WindowEnd: instantUTC(a.WindowEnd),
			ETAAt: optInstant(a.ETAAt), MinutesPastWindowStart: a.MinutesPastWindowStart,
			Trailers: toYardDockTrailerDTOs(a.Trailers), Sources: toYardDockSourceDTOs(a.Sources),
		})
	}
	dwell := make([]yardDockDwellDTO, 0, len(res.Brief.DwellOutliers))
	for _, d := range res.Brief.DwellOutliers {
		dwell = append(dwell, yardDockDwellDTO{
			Rank: d.Rank, Scope: d.Scope, Kind: d.Kind, TrailerId: d.TrailerId, UnitNumber: d.UnitNumber, LocationCode: d.LocationCode,
			DwellMinutes: d.DwellMinutes, ThresholdMinutes: d.ThresholdMinutes, ExcessMinutes: d.ExcessMinutes, Sources: toYardDockSourceDTOs(d.Sources),
		})
	}
	blocked := make([]yardDockBlockedMoveDTO, 0, len(res.Brief.BlockedMoves))
	for _, b := range res.Brief.BlockedMoves {
		blocked = append(blocked, yardDockBlockedMoveDTO{
			Rank: b.Rank, MoveId: b.MoveId, MoveState: b.MoveState, TrailerId: b.TrailerId, UnitNumber: b.UnitNumber, Hold: b.Hold,
			ReasonCode: b.ReasonCode, DestinationCode: b.DestinationCode, PriorityBand: b.PriorityBand, DueBy: optInstant(b.DueBy),
			RequestedAt: instantUTC(b.RequestedAt), Sources: toYardDockSourceDTOs(b.Sources),
		})
	}
	return yardDockBriefDTO{
		SiteId: res.SiteId, GeneratedAt: instantUTC(res.GeneratedAt),
		AtRisk:        section(res.AtRiskStatus, atRisk),
		DwellOutliers: section(res.DwellOutliersStatus, dwell),
		BlockedMoves:  section(res.BlockedMovesStatus, blocked),
	}
}

// optInstant is instantUTC for an optional time ("" when absent).
func optInstant(t *time.Time) string {
	if t == nil {
		return ""
	}
	return instantUTC(*t)
}
