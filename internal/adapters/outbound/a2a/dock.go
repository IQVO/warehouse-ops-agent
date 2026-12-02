package a2a

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// bookOrRescheduleSkill is the skill id the dock-scheduling agent advertises
// for booking or moving a carrier appointment (its ADR-0015 card, tag
// `write`, authority L3). This agent only ever asks for operation=reschedule.
const bookOrRescheduleSkill = "book_or_reschedule_appointment"

// operationReschedule is the only operation of that skill this agent sends;
// "book" is not reachable from here (the contract test pins it).
const operationReschedule = "reschedule"

// dockRescheduleTimeout bounds one delegation at the transport level.
const dockRescheduleTimeout = 10 * time.Second

// DockClient is the AppointmentRescheduler port over A2A: the
// yard-and-dock act slice's one write transport (ADR 0035). It implements no
// other write verb and calls exactly one skill with exactly one operation;
// the zero-write fitness tests and the card contract test pin both.
type DockClient struct {
	peer *peer
}

// NewDockClient builds the delegation client for the dock-scheduling agent
// reachable at baseURL (its root, e.g.
// http://dock-scheduling-a2a.<ns>:8093/ or its Agent Router path).
func NewDockClient(baseURL string, httpClient *http.Client) *DockClient {
	return &DockClient{peer: newPeer(baseURL, httpClient, dockRescheduleTimeout, ports.ErrDockAgentUnreachable)}
}

// appointmentChangeData is the data shape of the skill's answer
// (dock-scheduling ADR-0015): a local copy by design, so a drifting peer
// contract fails loudly here instead of being misread.
type appointmentChangeData struct {
	AppointmentChange *struct {
		Operation   string `json:"operation"`
		Appointment struct {
			AppointmentId string    `json:"appointmentId"`
			DoorCode      string    `json:"doorCode"`
			WindowStart   time.Time `json:"windowStart"`
			WindowEnd     time.Time `json:"windowEnd"`
			State         string    `json:"state"`
			Version       int64     `json:"version"`
		} `json:"appointment"`
		InitiatedBy struct {
			Via        string `json:"via"`
			ProposalId string `json:"proposalId"`
			ApprovedBy string `json:"approvedBy"`
			AgentId    string `json:"agentId"`
		} `json:"initiatedBy"`
		Replayed bool `json:"replayed"`
	} `json:"appointmentChange"`
}

// RescheduleAppointment delegates "move this BOOKED appointment to this window
// on this door" to the dock-scheduling agent and maps its answer onto the
// port's typed outcomes. The attribution arguments (proposalId, approvedBy,
// agentId) and the idempotencyKey are always sent: they are how the peer
// records who asked and who approved, and how it answers a retry with the
// stored answer instead of a second change. The answer is accepted only when
// it is the reschedule of THIS appointment, attributed to THIS proposal and
// approver; anything else is off-contract and whether the move happened is
// unknown (ErrDockAgentUnreachable).
func (c *DockClient) RescheduleAppointment(ctx context.Context, req ports.RescheduleAppointmentRequest) (ports.RescheduledAppointment, error) {
	ans, err := c.peer.ask(ctx, bookOrRescheduleSkill, map[string]any{
		"operation":       operationReschedule,
		"idempotencyKey":  req.IdempotencyKey,
		"proposalId":      req.ProposalId,
		"approvedBy":      req.ApprovedBy,
		"agentId":         req.AgentId,
		"appointmentId":   req.AppointmentId,
		"doorCode":        req.DoorCode,
		"windowStart":     req.WindowStart.UTC().Format(time.RFC3339),
		"windowEnd":       req.WindowEnd.UTC().Format(time.RFC3339),
		"expectedVersion": req.ExpectedVersion,
	})
	if err != nil {
		return ports.RescheduledAppointment{}, err
	}
	if ans.problem != nil {
		return ports.RescheduledAppointment{}, mapDockProblem(ans.problem)
	}
	var data appointmentChangeData
	if err := json.Unmarshal(ans.data, &data); err != nil || data.AppointmentChange == nil {
		return ports.RescheduledAppointment{}, c.peer.fail("answer carries no appointmentChange and no problem")
	}
	ch := data.AppointmentChange
	switch {
	case ch.Operation != operationReschedule:
		return ports.RescheduledAppointment{}, c.peer.fail("answer is operation %q, want %q", ch.Operation, operationReschedule)
	case ch.Appointment.AppointmentId != req.AppointmentId:
		return ports.RescheduledAppointment{}, c.peer.fail("answer is about appointment %q, asked for %q", ch.Appointment.AppointmentId, req.AppointmentId)
	case ch.InitiatedBy.ProposalId != req.ProposalId || ch.InitiatedBy.ApprovedBy != req.ApprovedBy:
		return ports.RescheduledAppointment{}, c.peer.fail("answer does not echo the proposal and approver it was given (attribution not recorded)")
	}
	a := ch.Appointment
	return ports.RescheduledAppointment{
		AppointmentId: a.AppointmentId, DoorCode: a.DoorCode, WindowStart: a.WindowStart.UTC(), WindowEnd: a.WindowEnd.UTC(),
		State: a.State, Version: a.Version, Replayed: ch.Replayed,
	}, nil
}

// mapDockProblem maps the peer's RFC 7807-shaped in-band problem onto this
// context's typed outcomes, preserving its detail text: 404 an unknown
// appointment or door, 412 (and a concurrent-update 409) a stale version,
// any other 409 or 422 a domain rule (door booked or closed, window in the
// past, suspended carrier, ...), 400 refused arguments; anything else is an
// upstream failure.
func mapDockProblem(p *problem) error {
	switch {
	case p.Status == 404:
		return fmt.Errorf("%w: %s", ports.ErrAppointmentNotFound, p.Detail)
	case p.Status == 412 || (p.Status == 409 && strings.HasSuffix(p.Type, "/concurrent-update")):
		return fmt.Errorf("%w: %s", ports.ErrAppointmentChanged, p.Detail)
	case p.Status == 409 || p.Status == 422:
		return fmt.Errorf("%w: %s", ports.ErrRescheduleRejected, p.Detail)
	case p.Status == 400:
		return fmt.Errorf("%w: %s", ports.ErrRescheduleInvalid, p.Detail)
	default:
		return fmt.Errorf("%w: agent problem %d %s: %s", ports.ErrDockAgentUnreachable, p.Status, p.Title, p.Detail)
	}
}

// compile-time proof the adapter satisfies the port.
var _ ports.AppointmentRescheduler = (*DockClient)(nil)
