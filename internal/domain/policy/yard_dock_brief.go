// Package policy: the yard-and-dock brief (ADR 0035).
//
// BuildYardDockBrief correlates what dock-scheduling and yard-management
// returned for one site into three ranked lists: appointments at risk with
// the door and the trailers involved, dwell outliers, and holds that block an
// open yard move. Every figure is a reading returned verbatim or a plain
// comparison/subtraction of two readings (an ETA minus a window start, an
// arrival to now, a dwell against the site's own declared threshold); nothing
// is estimated and no threshold is invented. A trailer kind with no declared
// threshold is never called an outlier.
//
// Ranking is deterministic and total (a final tie-break on the id), so the
// same readings always give the same order. Every item carries the source
// tool and the ids it was read from.
//
// Pure values and functions only (no ports, no I/O, no clock: the caller
// passes AsOf).
package policy

import (
	"cmp"
	"slices"
	"time"
)

// Source tools named on every item (the read tool each fact came from).
const (
	toolDockAtRisk   = "dock-scheduling list_at_risk_appointments"
	toolYardBoard    = "yard-management get_yard_board"
	toolYardPolicy   = "yard-management get_yard_policy"
	toolYardDwell    = "yard-management get_yard_dwell_report"
	toolYardMoves    = "yard-management list_moves"
	moveStateOpenReq = "REQUESTED"
	moveStateOpenClm = "CLAIMED"
)

// Dwell outlier scopes.
const (
	// DwellScopeTrailer: one trailer on site now, dwell = AsOf - arrival.
	DwellScopeTrailer = "trailer"
	// DwellScopeKind: one row of the dwell report (a trailer kind), whose
	// maximum dwell is above the site's threshold for that kind.
	DwellScopeKind = "kind"
)

// Reason codes of a blocked move. Part of the published contract.
const (
	// ReasonHoldBlocksDoorMove: the trailer is on hold and its open move
	// goes to a door; yard-management does not dock or move a held trailer
	// to a door.
	ReasonHoldBlocksDoorMove = "hold_blocks_door_move"
	// ReasonHoldOnTrailerWithOpenMove: the trailer is on hold and has an
	// open move to somewhere else; it needs a person to look at both.
	ReasonHoldOnTrailerWithOpenMove = "hold_on_trailer_with_open_move"
)

// YardDockSource names the read tool and the ids a fact came from.
type YardDockSource struct {
	Tool string
	IDs  []string
}

// AtRiskAppointment is one list_at_risk_appointments reading. ETAAt is nil
// when the carrier reported none.
type AtRiskAppointment struct {
	AppointmentId string
	SiteId        string
	DoorCode      string
	Direction     string
	CarrierSCAC   string
	State         string
	AtRiskCause   string
	Version       int
	WindowStart   time.Time
	WindowEnd     time.Time
	ETAAt         *time.Time
	CheckedIn     bool
}

// YardTrailerReading is one trailer of get_yard_board. Hold and
// AppointmentId are empty when the trailer has none.
type YardTrailerReading struct {
	TrailerId     string
	UnitNumber    string
	Kind          string
	State         string
	LocationCode  string
	AppointmentId string
	Hold          string
	ArrivedAt     time.Time
}

// YardMoveReading is one list_moves reading.
type YardMoveReading struct {
	MoveId      string
	TrailerId   string
	State       string
	Reason      string
	Band        int
	DueBy       *time.Time
	RequestedAt time.Time
	ToCode      string
	ToKind      string
}

// DwellRowReading is one get_yard_dwell_report row (one trailer kind).
type DwellRowReading struct {
	Kind            string
	Trailers        int
	MaxDwellMinutes int
}

// YardDockInputs is everything the brief is built from.
type YardDockInputs struct {
	SiteId string
	AsOf   time.Time
	AtRisk []AtRiskAppointment
	// Trailers are the trailers of the yard board (on site now).
	Trailers []YardTrailerReading
	// Moves are the open moves of list_moves (the policy re-checks state).
	Moves []YardMoveReading
	// DwellRows are the rows of the dwell report; may be empty (the
	// analytics read side is not wired until yard-management does).
	DwellRows []DwellRowReading
	// DwellThresholds is get_yard_policy's dwellThresholdMinutes by kind.
	DwellThresholds map[string]int
}

// InvolvedTrailer is a yard trailer carrying an at-risk appointment.
type InvolvedTrailer struct {
	TrailerId    string
	UnitNumber   string
	State        string
	LocationCode string
	Hold         string
}

// AtRiskItem is one ranked at-risk appointment. MinutesPastWindowStart is
// the ETA minus the window start, only when the carrier reported an ETA.
type AtRiskItem struct {
	Rank                   int
	AppointmentId          string
	DoorCode               string
	Direction              string
	CarrierSCAC            string
	Cause                  string
	Version                int
	WindowStart            time.Time
	WindowEnd              time.Time
	ETAAt                  *time.Time
	MinutesPastWindowStart *int
	CheckedIn              bool
	Trailers               []InvolvedTrailer
	Sources                []YardDockSource
}

// DwellOutlier is one ranked dwell outlier. TrailerId is empty for the kind
// scope.
type DwellOutlier struct {
	Rank             int
	Scope            string
	Kind             string
	TrailerId        string
	UnitNumber       string
	LocationCode     string
	DwellMinutes     int
	ThresholdMinutes int
	ExcessMinutes    int
	Sources          []YardDockSource
}

// BlockedMove is one open move of a trailer on hold.
type BlockedMove struct {
	Rank            int
	MoveId          string
	MoveState       string
	TrailerId       string
	UnitNumber      string
	Hold            string
	ReasonCode      string
	DestinationCode string
	PriorityBand    int
	DueBy           *time.Time
	RequestedAt     time.Time
	Sources         []YardDockSource
}

// YardDockBrief is the ranked answer. Every list is non-nil.
type YardDockBrief struct {
	AtRisk        []AtRiskItem
	DwellOutliers []DwellOutlier
	BlockedMoves  []BlockedMove
}

// BuildYardDockBrief ranks the three sections from the readings.
func BuildYardDockBrief(in YardDockInputs) YardDockBrief {
	return YardDockBrief{
		AtRisk:        rankAtRisk(in),
		DwellOutliers: rankDwellOutliers(in),
		BlockedMoves:  rankBlockedMoves(in),
	}
}

// MinutesBetween returns the whole minutes from a to b (floor, may be
// negative).
func MinutesBetween(a, b time.Time) int { return int(b.Sub(a) / time.Minute) }

func rankAtRisk(in YardDockInputs) []AtRiskItem {
	items := make([]AtRiskItem, 0, len(in.AtRisk))
	for _, a := range in.AtRisk {
		item := AtRiskItem{
			AppointmentId: a.AppointmentId, DoorCode: a.DoorCode, Direction: a.Direction, CarrierSCAC: a.CarrierSCAC,
			Cause: a.AtRiskCause, Version: a.Version, WindowStart: a.WindowStart, WindowEnd: a.WindowEnd, ETAAt: a.ETAAt, CheckedIn: a.CheckedIn,
			Sources: []YardDockSource{{Tool: toolDockAtRisk, IDs: []string{a.AppointmentId}}},
		}
		if a.ETAAt != nil {
			m := MinutesBetween(a.WindowStart, *a.ETAAt)
			item.MinutesPastWindowStart = &m
		}
		item.Trailers = trailersOf(a.AppointmentId, in.Trailers)
		if len(item.Trailers) > 0 {
			ids := make([]string, 0, len(item.Trailers))
			for _, t := range item.Trailers {
				ids = append(ids, t.TrailerId)
			}
			item.Sources = append(item.Sources, YardDockSource{Tool: toolYardBoard, IDs: ids})
		}
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b AtRiskItem) int {
		return cmp.Or(
			a.WindowStart.Compare(b.WindowStart),
			// a later carrier first; no ETA reported ranks after any ETA
			-cmp.Compare(latenessKey(a), latenessKey(b)),
			cmp.Compare(a.AppointmentId, b.AppointmentId),
		)
	})
	for i := range items {
		items[i].Rank = i + 1
	}
	return items
}

func latenessKey(a AtRiskItem) int {
	if a.MinutesPastWindowStart == nil {
		return -1 << 31
	}
	return *a.MinutesPastWindowStart
}

func trailersOf(appointmentId string, board []YardTrailerReading) []InvolvedTrailer {
	var out []InvolvedTrailer
	for _, t := range board {
		if t.AppointmentId == appointmentId && appointmentId != "" {
			out = append(out, InvolvedTrailer{TrailerId: t.TrailerId, UnitNumber: t.UnitNumber, State: t.State, LocationCode: t.LocationCode, Hold: t.Hold})
		}
	}
	slices.SortFunc(out, func(a, b InvolvedTrailer) int { return cmp.Compare(a.TrailerId, b.TrailerId) })
	return out
}

func rankDwellOutliers(in YardDockInputs) []DwellOutlier {
	out := make([]DwellOutlier, 0)
	for _, t := range in.Trailers {
		limit, known := in.DwellThresholds[t.Kind]
		if !known || t.ArrivedAt.IsZero() {
			continue
		}
		dwell := MinutesBetween(t.ArrivedAt, in.AsOf)
		if dwell <= limit {
			continue
		}
		out = append(out, DwellOutlier{
			Scope: DwellScopeTrailer, Kind: t.Kind, TrailerId: t.TrailerId, UnitNumber: t.UnitNumber, LocationCode: t.LocationCode,
			DwellMinutes: dwell, ThresholdMinutes: limit, ExcessMinutes: dwell - limit,
			Sources: []YardDockSource{{Tool: toolYardBoard, IDs: []string{t.TrailerId}}, {Tool: toolYardPolicy, IDs: []string{in.SiteId}}},
		})
	}
	for _, r := range in.DwellRows {
		limit, known := in.DwellThresholds[r.Kind]
		if !known || r.MaxDwellMinutes <= limit {
			continue
		}
		out = append(out, DwellOutlier{
			Scope: DwellScopeKind, Kind: r.Kind,
			DwellMinutes: r.MaxDwellMinutes, ThresholdMinutes: limit, ExcessMinutes: r.MaxDwellMinutes - limit,
			Sources: []YardDockSource{{Tool: toolYardDwell, IDs: []string{r.Kind}}, {Tool: toolYardPolicy, IDs: []string{in.SiteId}}},
		})
	}
	slices.SortStableFunc(out, func(a, b DwellOutlier) int {
		return cmp.Or(
			-cmp.Compare(a.ExcessMinutes, b.ExcessMinutes),
			cmp.Compare(a.Scope, b.Scope),
			cmp.Compare(a.TrailerId, b.TrailerId),
			cmp.Compare(a.Kind, b.Kind),
		)
	})
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

func rankBlockedMoves(in YardDockInputs) []BlockedMove {
	held := map[string]YardTrailerReading{}
	for _, t := range in.Trailers {
		if t.Hold != "" {
			held[t.TrailerId] = t
		}
	}
	out := make([]BlockedMove, 0)
	for _, m := range in.Moves {
		if m.State != moveStateOpenReq && m.State != moveStateOpenClm {
			continue
		}
		t, isHeld := held[m.TrailerId]
		if !isHeld {
			continue
		}
		reason := ReasonHoldOnTrailerWithOpenMove
		if m.ToKind == "DOOR" {
			reason = ReasonHoldBlocksDoorMove
		}
		out = append(out, BlockedMove{
			MoveId: m.MoveId, MoveState: m.State, TrailerId: m.TrailerId, UnitNumber: t.UnitNumber, Hold: t.Hold, ReasonCode: reason,
			DestinationCode: m.ToCode, PriorityBand: m.Band, DueBy: m.DueBy, RequestedAt: m.RequestedAt,
			Sources: []YardDockSource{{Tool: toolYardMoves, IDs: []string{m.MoveId}}, {Tool: toolYardBoard, IDs: []string{m.TrailerId}}},
		})
	}
	slices.SortStableFunc(out, func(a, b BlockedMove) int {
		return cmp.Or(
			// a due time first (soonest), no due time last
			cmpDue(a.DueBy, b.DueBy),
			a.RequestedAt.Compare(b.RequestedAt),
			cmp.Compare(a.MoveId, b.MoveId),
		)
	})
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

func cmpDue(a, b *time.Time) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return a.Compare(*b)
}
