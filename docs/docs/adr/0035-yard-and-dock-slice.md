---
id: 0035-yard-and-dock-slice
title: "0035 — Yard and dock slice (act slice #3): a ranked brief, a shadow-first reschedule proposal, one human-approved reschedule delegated over A2A"
sidebar_label: "0035 · yard and dock slice"
description: "The agent consumes its dock-scheduling and yard-management MCP clients for a ranked yard_dock_brief and a deterministic propose_reschedule_appointment (token-less L2 in the shadow stage). A propose then approve flow (HMAC token bound to appointment, door, window and version) delegates ONE reschedule to dock-scheduling's book_or_reschedule_appointment A2A skill (operation=reschedule). REST-only write, never an MCP tool, never reachable by the LLM; the A2A client allow-list grows from three to four."
---

# ADR 0035: Yard and dock slice (act slice #3)

## Status

Accepted (2026-12-02). Adds the **third** human-gated act slice beside
[ADR 0027](./0027-act-slice-human-confirmed-work-release.md) (release the next
work unit) and [ADR 0029](./0029-labor-reallocation-act-slice.md) (labor
reallocation), and consumes the two clients [ADR 0032](./0032-yard-mcp-clients-dock-scheduling-and-yard-management.md)
wired but left unused. Re-pins the zero-write guarantee as "exactly these three
slices". Builds on [ADR 0004](./0004-llm-reasoner-behind-the-policy-layer.md)
(the LLM's actuators stay allow-listed MCP reads),
[ADR 0006](./0006-fleet-wide-auth-removal.md) (no authentication),
[ADR 0030](./0030-act-slice-idempotency-key-store.md) and
[ADR 0033](./0033-act-problem-types-have-a-replay-class.md) (idempotency keys and
problem types of every act POST). Peer contract: dock-scheduling's A2A skill
`book_or_reschedule_appointment` (its ADR 0015), authority `L3`.

## Context

The yard and the dock are two contexts that never see each other: dock-scheduling
knows an appointment is at risk (late ETA, a door overlap), yard-management knows
which trailers are on the yard, how long they have sat and which are on hold.
Only this agent can read both. Today it consumes neither (ADR 0032: "wired, no
consuming use case yet"), so the operator correlates two screens by hand and
then acts in a third.

The fleet's agentic standard asks the next step to be a proposal a human
approves, introduced with a shadow period before any authority is granted
(propose → simulate → approve → execute). Constraints:

- **No new pod and no new state.** The agent owns no database and no Kafka
  producer ([ADR 0001](./0001-warehouse-ops-agent-placement.md)).
- **Do not invent thresholds.** yard-management declares its own dwell
  thresholds per trailer kind through `get_yard_policy`; dock-scheduling
  declares what is at risk. This agent reports and subtracts, it does not
  estimate.
- **The dock keeps every invariant.** Doors, carriers, windows and the
  appointment version belong to dock-scheduling; this agent only asks.

## Decision

### 1. The read side: a ranked `yard_dock_brief`

`usecases.YardDockBrief` (`GET /yard-dock-brief?siteId=`, MCP `get_yard_dock_brief`,
authority `L1`) reads, with the REAL tool names pinned by the golden registries
under `internal/adapters/outbound/mcpclient/testdata`:

- dock-scheduling `list_at_risk_appointments`;
- yard-management `get_yard_board`, `get_yard_policy`, `get_yard_dwell_report`,
  `list_moves`.

`policy.BuildYardDockBrief` is pure and ranks three sections deterministically
(every ranking ends on the id): **appointments at risk** (soonest window first,
with the door and the trailers the yard board shows for that appointment),
**dwell outliers** (minutes over the site's own threshold for the trailer's
kind; a kind with no declared threshold is never an outlier) and **holds that
block an open move** (open `REQUESTED` / `CLAIMED` moves of trailers the board
shows on hold, by due time). Every item carries the source tool and the ids.
Each section fails independently and says so (`omitted` with a reason, and
`complete=false` when the page bound of 5 x 100 was reached): an omitted
section is never "nothing to report". With only one MCP endpoint set the other
half's sections are omitted with `not configured`.

### 2. The shadow stage: a token-less proposal

`policy.NextValidSlot` chooses ONE appointment's next valid slot **from the
dock reads only** (`list_at_risk_appointments`, `get_dock_calendar`,
`get_door_availability`): the earliest slot on the appointment's **own door**,
of its own length, starting no earlier than now, its original start and the
carrier's ETA, on the site's slot grid, wholly inside the door's free windows,
and never the current window. Reason codes (`appointment_at_risk`,
`appointment_at_risk_late_eta`, `appointment_at_risk_door_overlap`,
`next_free_slot_same_door`), the verbatim readings and the next read-only check
come with it; at-risk appointments passed over are listed with the reason. The
yard reads only decorate (trailers): a down yard never blocks a proposal.

`usecases.RescheduleOutlook` is exposed as the MCP tool
`propose_reschedule_appointment` (`ReadOnlyHint: true`, authority `L2`). It
holds **no signer and no write port** and answers no token, proposal id or
expiry. With `DOCK_SCHEDULING_A2A_URL` unset this is the whole feature: the
agent says what it WOULD ask dock-scheduling to do, a person compares that with
what they do, and nothing can be approved. That is the shadow period; granting
the write is a deployment change (one value), not a code change.

### 3. Propose then approve, one token per change

| Call | Effect |
|---|---|
| `POST /yard-dock/reschedule/proposals` `{siteId, appointmentId?}` | Runs the same outlook and mints ONE token bound to the exact change: appointment, door, window **and the appointment version read**. `proposalId` is `ydp-<nonce>`. **Writes nothing.** |
| `POST /yard-dock/reschedule/proposals/{proposalId}/approvals` `{token, approvedBy}` | Verifies the token, checks it is the proposal in the URL, consumes it and delegates ONE reschedule. |

The token reuses the ADR 0027 signer with its own **token kind** (action
`reschedule_appointment`): a release or reallocation token is not redeemable
here and a reschedule token is not redeemable there (tested both ways). It is a
process gate, **not authentication**. Everything else follows ADR 0027/0029:
**at most once** (the nonce is consumed before delegating; an ambiguous failure
is re-proposed by a human, never retried), `approvedBy` required and sanitised,
and a bad, expired or foreign token refused before the peer is called. Both
routes take an `Idempotency-Key` and use the ADR 0033 problem types
(`appointment-not-at-risk`, `reschedule-invalid`, `appointment-changed`,
`reschedule-rejected`, `appointment-not-found`, ...).

### 4. Delegation: A2A `book_or_reschedule_appointment`, `operation=reschedule`

`ports.AppointmentRescheduler.RescheduleAppointment` is the third write port;
its only implementation is `DockClient` in `internal/adapters/outbound/a2a`
(the **fourth** client there). It sends exactly the argument names pinned in a
**copy of dock-scheduling's published Agent Card**
(`testdata/dock_scheduling_agent_card.json`, taken from dock-scheduling
`origin/develop`; refreshed, never deleted, when the peer changes):
`{operation: "reschedule", appointmentId, doorCode, windowStart, windowEnd,
expectedVersion, idempotencyKey, proposalId, approvedBy, agentId:
"warehouse-ops-agent"}`. `operation=book` is not reachable from this agent. The
`idempotencyKey` is derived from the proposal id (`reschedule-<proposalId>`), so
a replay of the same approval is the same request to the peer. Peer problems
map to typed errors:

| Peer answer | Port error | REST status |
|---|---|---|
| the appointment changed since it was proposed (`expectedVersion` mismatch) | `ErrAppointmentChanged` | `409` |
| business rule (door booked or closed, window in the past, carrier suspended, ...) | `ErrRescheduleRejected` | `409` |
| unknown appointment or door (404) | `ErrAppointmentNotFound` | `404` |
| refused arguments (400) | `ErrRescheduleInvalid` | `400` |
| anything else / unreachable / off-contract | `ErrDockAgentUnreachable` | `502` |

dock-scheduling stamps `initiated_by` (via `a2a`, proposal id, approver, agent
id) from the attribution arguments; this agent never writes that field.

### 5. Surface and feature switches

- `GET /yard-dock-brief` and the two POST routes are REST; the chart's
  dedicated read-only-CORS act route now also matches `/yard-dock`, and the
  main route does not.
- `DOCK_SCHEDULING_MCP_ENDPOINT` / `YARD_MANAGEMENT_MCP_ENDPOINT` (existing,
  ADR 0032) switch the read side on; neither set = no brief, no tool.
- `DOCK_SCHEDULING_A2A_URL` (new; chart value
  `upstreams.dockScheduling.a2aEndpoint`, default empty) switches the act on.
  Unset = both POST routes answer `503` and no write adapter is built. A
  malformed value is a startup error; setting it without
  `DOCK_SCHEDULING_MCP_ENDPOINT` is a startup error (a proposal without its
  readings would be a guess).

### 6. The guarantee is re-pinned for exactly three slices

`internal/architecture/zerowrite/act_slice_test.go` now pins: exactly the six
routes of the three propose/approve pairs register a non-GET method; the A2A
SDK stays in one adapter package, which holds exactly **four** clients and
whose skill constants are exactly `release_next_work`, `assign_labor` and
`book_or_reschedule_appointment` (writes) plus `find_exceptions` (read);
`ReleaseNextWork`, `AssignLabor` and `RescheduleAppointment` are each declared
exactly twice (port and adapter) while `RevokeReservation` and `CompleteTask`
stay forbidden; and neither the act use cases, the confirmation gate nor the
write ports are reachable from the MCP server or the LLM reasoner. This is the
deliberate extension of the `TestNoOutboundA2AClient` allow-list this ADR
exists to justify.

### 7. Governance and rollout

The ladder is L1 (the brief) → L2 (the token-less proposal, shadow) → L3 (the
human-approved write). The approver is never the model: the act use case has no
path from MCP or the reasoner. The first write granted is rescheduling ONE
appointment; every other write verb of dock-scheduling and yard-management
(holds, moves, gate events, bookings, cancellations) stays out of reach of this
agent.

## Consequences

- **Third write in this agent**: one appointment per confirmation, on its own
  door, dock-scheduling-enforced invariants, a named human approver recorded
  downstream, protected against a stale read by `expectedVersion`.
- **Auditable without storing anything**: propose, replay refusal, delegation
  and failure are structured log lines carrying `proposalId`, `appointmentId`
  and the sanitised approver; the A2A hop is a traced `invoke_agent` span.
- **The proposal only moves within the same door.** Moving to another door, or
  dwell and hold remediation, is deliberately out: no read tells this agent
  which other door is compatible with the carrier.
- **The yard contributes evidence, not decisions.** Dwell outliers and blocked
  moves are reported, never acted on.
- **The proposal can be refused by the peer** (a window taken between the read
  and the approval): that is the `expectedVersion` guard and the peer's own
  rules, surfaced as a `409`, and the human proposes again.
- The used-nonce set is process-local (`replicaCount: 1`), as in ADR 0027.

## Alternatives considered

- **A new `yard-dock-agent` pod.** Rejected: the agent already holds both
  clients and the signing gate; a pod adds an A2A hop and a second approver.
- **Reschedule through the MCP write tool of dock-scheduling.** Rejected: this
  agent's MCP clients call reads only; the write goes through the A2A skill,
  which carries the attribution arguments.
- **Estimating a dwell risk or ETA.** Rejected: no threshold is invented; only
  returned readings and subtractions are shown.
- **Letting the LLM pick the slot.** Rejected for this slice: the slot choice is
  deterministic and testable; a shadow-mode reasoner (agreement against the
  policy) is follow-up work that would not touch the write path.
