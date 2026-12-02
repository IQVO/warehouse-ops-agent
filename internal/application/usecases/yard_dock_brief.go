package usecases

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The yard-and-dock READ side (ADR 0035): the brief that correlates
// dock-scheduling's at-risk appointments with yard-management's board,
// policy, dwell report and open moves, ranked deterministically by
// policy.BuildYardDockBrief. It is read-only (list_*/get_* tools only), holds
// no signer and no write port, and is the half of the slice the MCP server
// and the REST GET may hold. Every list item carries the source tool and ids
// it was read from.

const (
	// yardDockPageSize and yardDockMaxPages bound one section's scan to
	// 500 records. A per-request work bound, not a business input: when
	// more remain the section says Complete=false and its list is a lower
	// bound; it never pretends the rest holds nothing.
	yardDockPageSize = 100
	yardDockMaxPages = 5
	// yardDwellWindow is the window of the dwell report read (a
	// presentation window; yard-management accepts at most 92 days).
	yardDwellWindow = 24 * time.Hour
)

// ErrYardDockNotConfigured is returned when neither dock-scheduling nor
// yard-management has an MCP endpoint (both *_MCP_ENDPOINT unset).
var ErrYardDockNotConfigured = errors.New("neither dock-scheduling nor yard-management is configured")

// YardDockSection is the honesty envelope of one brief section. Omitted is
// non-empty when the section could not be produced (an upstream failure or
// an endpoint the operator never configured) and says why; its list is then
// empty and MUST NOT be read as "nothing to report". Complete is false when
// the per-request page bound was reached, so the list is a lower bound.
// Notes name a source that failed while the section was still produced
// without it.
type YardDockSection struct {
	Omitted  string
	Complete bool
	Notes    []string
}

// YardDockBriefResult is one brief: the ranked sections plus the honesty
// envelope of each.
type YardDockBriefResult struct {
	SiteId      string
	GeneratedAt time.Time

	AtRiskStatus        YardDockSection
	DwellOutliersStatus YardDockSection
	BlockedMovesStatus  YardDockSection

	Brief policy.YardDockBrief
}

// YardDockBrief is the read-side use case. Dock and Yard may each be nil
// (their endpoint unset): the sections that need the missing upstream are
// omitted with the reason. Now nil means time.Now.
type YardDockBrief struct {
	Dock ports.DockSchedulingClient
	Yard ports.YardManagementClient
	Now  func() time.Time
}

func (uc *YardDockBrief) now() time.Time {
	if uc.Now != nil {
		return uc.Now()
	}
	return time.Now()
}

// Execute builds the brief for one site. Sections fail independently; only
// when EVERY attempted read failed does it return an error, so an
// unreachable pair of upstreams is a 502 and not an all-clear.
func (uc *YardDockBrief) Execute(ctx context.Context, siteId string) (YardDockBriefResult, error) {
	if uc == nil || (uc.Dock == nil && uc.Yard == nil) {
		return YardDockBriefResult{}, ErrYardDockNotConfigured
	}
	if err := validateReallocationID("siteId", siteId, true); err != nil {
		return YardDockBriefResult{}, err
	}
	now := uc.now()
	res := YardDockBriefResult{SiteId: siteId, GeneratedAt: now}
	in := policy.YardDockInputs{SiteId: siteId, AsOf: now}
	var firstErr error
	attempted, failed := 0, 0
	note := func(err error) string {
		attempted++
		if err == nil {
			return ""
		}
		failed++
		if firstErr == nil {
			firstErr = err
		}
		return err.Error()
	}

	// yard-management's board first: the at-risk items name the trailers on it.
	var board yardBoardReading
	var boardErr error
	if uc.Yard != nil {
		board, boardErr = uc.readBoard(ctx, siteId)
	}
	uc.fillDock(ctx, &res, &in, boardErr, note)

	if uc.Yard == nil {
		const off = "yard-management is not configured (YARD_MANAGEMENT_MCP_ENDPOINT unset)"
		res.DwellOutliersStatus.Omitted, res.BlockedMovesStatus.Omitted = off, off
	} else {
		in.Trailers = board.trailers
		uc.fillYard(ctx, &res, &in, board, boardErr, note)
	}

	if attempted > 0 && failed == attempted {
		return YardDockBriefResult{}, fmt.Errorf("yard_dock_brief: every read failed: %w", firstErr)
	}
	res.Brief = policy.BuildYardDockBrief(in)
	return res, nil
}

// fillDock reads dock-scheduling's at-risk appointments.
func (uc *YardDockBrief) fillDock(ctx context.Context, res *YardDockBriefResult, in *policy.YardDockInputs, boardErr error, note func(error) string) {
	if uc.Dock == nil {
		res.AtRiskStatus.Omitted = "dock-scheduling is not configured (DOCK_SCHEDULING_MCP_ENDPOINT unset)"
		return
	}
	items, complete, err := uc.readAtRisk(ctx, res.SiteId)
	res.AtRiskStatus.Omitted = note(err)
	res.AtRiskStatus.Complete = err == nil && complete
	in.AtRisk = items
	if err == nil && uc.Yard != nil && boardErr != nil {
		res.AtRiskStatus.Notes = append(res.AtRiskStatus.Notes, "yard-management get_yard_board failed, so no trailers are attached: "+boardErr.Error())
	}
}

// fillYard reads the yard's policy, dwell report and open moves and records
// what each section could (not) be built from.
func (uc *YardDockBrief) fillYard(ctx context.Context, res *YardDockBriefResult, in *policy.YardDockInputs, board yardBoardReading, boardErr error, note func(error) string) {
	siteId := res.SiteId
	boardOmit := note(boardErr)

	pol, polErr := uc.Yard.GetYardPolicy(ctx, siteId)
	polOmit := note(polErr)
	if polErr == nil {
		in.DwellThresholds = pol.DwellThresholdMinutes
	}
	report, repErr := uc.Yard.GetYardDwellReport(ctx, res.GeneratedAt.Add(-yardDwellWindow), res.GeneratedAt, siteId)
	repOmit := note(repErr)
	if repErr == nil {
		for _, r := range report.Rows {
			in.DwellRows = append(in.DwellRows, policy.DwellRowReading{Kind: r.Kind, Trailers: r.Trailers, MaxDwellMinutes: r.MaxDwellMinutes})
		}
	}
	d := &res.DwellOutliersStatus
	switch {
	case polErr != nil:
		d.Omitted = "yard-management get_yard_policy failed, so no dwell threshold is known: " + polOmit
	case boardErr != nil && repErr != nil:
		d.Omitted = "yard-management get_yard_board and get_yard_dwell_report both failed: " + boardOmit + "; " + repOmit
	default:
		d.Complete = true
		if boardErr != nil {
			d.Notes = append(d.Notes, "yard-management get_yard_board failed, so trailers on site now are not judged: "+boardOmit)
			in.Trailers = nil
		}
		if repErr != nil {
			d.Notes = append(d.Notes, "yard-management get_yard_dwell_report failed, so the kind rows are not judged: "+repOmit)
		}
	}

	moves, movesComplete, movesErr := uc.readOpenMoves(ctx, siteId)
	movesOmit := note(movesErr)
	b := &res.BlockedMovesStatus
	switch {
	case boardErr != nil:
		b.Omitted = "yard-management get_yard_board failed, so no hold is known: " + boardOmit
	case movesErr != nil:
		b.Omitted = movesOmit
	default:
		b.Complete = movesComplete && board.complete
		in.Moves = moves
	}
}

// atRiskRanked is the at-risk section alone, ranked, with the yard's trailers
// attached when yard-management is configured and answers (a failing board
// only leaves the trailers off; the reschedule proposal does not need them).
func (uc *YardDockBrief) atRiskRanked(ctx context.Context, siteId string, now time.Time) ([]policy.AtRiskItem, error) {
	if uc.Dock == nil {
		return nil, ErrDockSchedulingNotConfigured
	}
	items, _, err := uc.readAtRisk(ctx, siteId)
	if err != nil {
		return nil, err
	}
	in := policy.YardDockInputs{SiteId: siteId, AsOf: now, AtRisk: items}
	if uc.Yard != nil {
		if board, err := uc.readBoard(ctx, siteId); err == nil {
			in.Trailers = board.trailers
		}
	}
	return policy.BuildYardDockBrief(in).AtRisk, nil
}

// ---------------------------------------------------------------- reads ----

// yardBoardReading is the board flattened to the trailers on site.
type yardBoardReading struct {
	trailers []policy.YardTrailerReading
	complete bool
}

func (uc *YardDockBrief) readBoard(ctx context.Context, siteId string) (yardBoardReading, error) {
	b, err := uc.Yard.GetYardBoard(ctx, siteId)
	if err != nil {
		return yardBoardReading{}, fmt.Errorf("yard-management get_yard_board: %w", err)
	}
	seen := map[string]bool{}
	out := yardBoardReading{complete: true}
	add := func(t *ports.YardTrailer, slotCode string) {
		if t == nil || seen[t.TrailerID] {
			return
		}
		seen[t.TrailerID] = true
		out.trailers = append(out.trailers, toTrailerReading(*t, slotCode))
	}
	for _, s := range b.Doors {
		add(s.Trailer, s.Code)
	}
	for _, s := range b.Spots {
		add(s.Trailer, s.Code)
	}
	for i := range b.InMove {
		add(&b.InMove[i], "")
	}
	return out, nil
}

func toTrailerReading(t ports.YardTrailer, slotCode string) policy.YardTrailerReading {
	r := policy.YardTrailerReading{
		TrailerId: t.TrailerID, UnitNumber: t.UnitNumber, Kind: t.Kind, State: t.State,
		LocationCode: slotCode, AppointmentId: deref(t.AppointmentID), Hold: deref(t.Hold), ArrivedAt: t.ArrivedAt,
	}
	if t.Location != nil {
		r.LocationCode = t.Location.Code
	}
	return r
}

func (uc *YardDockBrief) readAtRisk(ctx context.Context, siteId string) ([]policy.AtRiskAppointment, bool, error) {
	var out []policy.AtRiskAppointment
	cursor := ""
	for page := 0; page < yardDockMaxPages; page++ {
		p, err := uc.Dock.ListAtRiskAppointments(ctx, siteId, yardDockPageSize, cursor)
		if err != nil {
			return nil, false, fmt.Errorf("dock-scheduling list_at_risk_appointments: %w", err)
		}
		for _, a := range p.Items {
			out = append(out, toAtRiskReading(a))
		}
		if p.NextCursor == "" {
			return out, true, nil
		}
		cursor = p.NextCursor
	}
	return out, false, nil
}

func toAtRiskReading(a ports.DockAppointment) policy.AtRiskAppointment {
	r := policy.AtRiskAppointment{
		AppointmentId: a.AppointmentID, SiteId: a.SiteID, DoorCode: a.DoorCode, Direction: a.Direction,
		CarrierSCAC: deref(a.CarrierSCAC), State: a.State, AtRiskCause: deref(a.AtRiskCause), Version: a.Version,
		WindowStart: a.WindowStart, WindowEnd: a.WindowEnd,
		CheckedIn: a.Arrival != nil && a.Arrival.CheckedInAt != nil,
	}
	if a.ETA != nil {
		eta := a.ETA.ETAAt
		r.ETAAt = &eta
	}
	return r
}

func (uc *YardDockBrief) readOpenMoves(ctx context.Context, siteId string) ([]policy.YardMoveReading, bool, error) {
	var out []policy.YardMoveReading
	complete := true
	for _, state := range []string{"REQUESTED", "CLAIMED"} {
		cursor := ""
		done := false
		for page := 0; page < yardDockMaxPages; page++ {
			p, err := uc.Yard.ListMoves(ctx, ports.YardMoveQuery{SiteID: siteId, State: state, Limit: yardDockPageSize, Cursor: cursor})
			if err != nil {
				return nil, false, fmt.Errorf("yard-management list_moves (%s): %w", state, err)
			}
			for _, m := range p.Items {
				out = append(out, toMoveReading(m))
			}
			if p.NextCursor == "" {
				done = true
				break
			}
			cursor = p.NextCursor
		}
		if !done {
			complete = false
		}
	}
	return out, complete, nil
}

func toMoveReading(m ports.YardMove) policy.YardMoveReading {
	return policy.YardMoveReading{
		MoveId: m.MoveID, TrailerId: m.TrailerID, State: m.State, Reason: m.Reason, Band: m.Priority.Band, DueBy: m.Priority.DueBy,
		RequestedAt: m.RequestedAt, ToCode: m.To.Code, ToKind: m.To.Kind,
	}
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
