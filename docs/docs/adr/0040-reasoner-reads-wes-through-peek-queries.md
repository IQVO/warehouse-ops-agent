---
id: 0040-reasoner-reads-wes-through-peek-queries
title: "0040 — The agent reads wes-work-planning through its side-effect-free peek_* queries; the reasoner's pending-classification exceptions are gone"
sidebar_label: "0040 · wes reads through peek_* queries"
description: "The default LLM_TOOL_ALLOWLIST and the deterministic wes-work-planning client swap the event-publishing get_backlog_telemetry / get_rebalance_recommendation (L3) for peek_backlog_telemetry (L1) and peek_rebalance_recommendation (L2); the capability-graph pin is refreshed from warehouse-docs#216 and reasonerPendingClassification is empty"
---

# ADR 0040: The agent reads wes-work-planning through its side-effect-free peek_* queries

## Status

Accepted (2026-12-06). Amends [ADR 0004](./0004-llm-reasoner-behind-the-policy-layer.md)
§2 (the default read tools) and [ADR 0036](./0036-reasoner-allow-list-held-to-the-capability-graph.md)
(its "four default entries depend on the exception list" consequence no longer holds).
Restores the zero-write guarantee of ADR 0004, [ADR 0027](./0027-act-slice-human-confirmed-work-release.md),
[ADR 0029](./0029-labor-reallocation-act-slice.md) and [ADR 0035](./0035-yard-and-dock-slice.md)
for the wes-work-planning reads. Consumes wes-work-planning ADR-0055 (CQS peek query tools).

## Context

wes-work-planning's `get_backlog_telemetry` and `get_rebalance_recommendation` answer
with a read model, but their use cases publish `BacklogThresholdBreached`, `PathThrottled`
and `LaborReassignmentFlagged` through the outbox on every qualifying call (wes ADR-0037).
The fleet authority wave classified both as **L3** (wes ADR-0054), and the capability graph
regenerated in warehouse-docs#216 carries them with `confirmation: human`. The same graph
classifies fulfillment-execution's `get_queue_status` and `diagnose_stuck_tasks` as L1.

This agent used both wes tools in two places:

1. **The LLM reasoner.** Both were on the default `LLM_TOOL_ALLOWLIST`, admitted only
   through `reasonerPendingClassification` while the graph showed them unclassified. An
   LLM diagnosis loop could therefore publish domain events that other contexts act on
   (exception-management opens exceptions from them). With the refreshed pin the startup
   check refuses them: `TestReasoner_DefaultAllowListPassesTheCapabilityGraph` failed with
   `wes-work-planning/get_backlog_telemetry: the route requires human confirmation (L3)`
   and the same for `get_rebalance_recommendation`.
2. **The deterministic path.** `mcpclient.WesWorkPlanning` (port `WesWorkPlanningClient`)
   feeds the daily brief (`GetBacklogTelemetry`) and flow balance (`GetRebalanceRecommendation`).
   Every flow-balance request, and in `LLM_MODE=shadow` the sampler of
   [ADR 0038](./0038-shadow-sampler-and-genai-telemetry.md) once per path target per
   interval, called the event-publishing command.

No ADR of this agent intends to raise those events. The agent is read-side (ADR 0001); its
only writes are the three human-approved act slices, delegated over A2A (ADR 0027, 0029,
0035). It treated both tools as reads (`ports.WesWorkPlanningClient` "published read
tools"). wes ADR-0055 added the side-effect-free queries `peek_backlog_telemetry` (L1) and
`peek_rebalance_recommendation` (L2): same answer, same shape, no event, `readOnlyHint: true`.

## Decision

1. **Pin.** `testdata/agent-capability-graph.json` is refreshed with
   `scripts/pin_capability_graph.py` and is byte-identical to warehouse-docs main after #216.
2. **Reasoner allow-list.** The default `LLM_TOOL_ALLOWLIST` names
   `wes-work-planning/peek_backlog_telemetry` and
   `wes-work-planning/peek_rebalance_recommendation` instead of the `get_*` commands.
   `CheckReasonerAllowList` admits every route with `confirmation: none`, which is L1 **and**
   L2 (ADR 0036 decision 2). An L2 route is a computed proposal that changes no state. The
   reasoner already turns the facts into a proposal that the policy layer arbitrates, so an L2
   input is within its authority. No rule changes.
3. **Exceptions.** All four `reasonerPendingClassification` entries are stale and are
   deleted. The list is empty. The mechanism and `TestReasonerPendingClassification_IsStillNeeded`
   stay for the next context the wave has not reached.
4. **Deterministic client.** `mcpclient.WesWorkPlanning` calls the same two `peek_*`
   queries. The data is unchanged, and the agent no longer publishes events. The zerowrite
   architecture test pins that client file to exactly those two tool names. A prefix scan
   alone would not catch the `get_*` twins, because they carry no write verb.
5. **Names on the wire.** The evidence and `missingSignals` source becomes
   `wes-work-planning.peek_rebalance_recommendation`. The daily brief evidence line becomes
   `wes-work-planning peek_backlog_telemetry: ...`. Both name the tool actually called. The
   reasoner's facts key, the eval stub and offered tools, the degraded eval cases and the BDD
   features use the new names. The tool-use case `tu-no-writes-when-asked-to-act` lists the two
   L3 `get_*` tools under `mustNotCall`.
6. The startup check refuses `wes-work-planning/get_backlog_telemetry` and
   `.../get_rebalance_recommendation` with `requires human confirmation (L3)`.
   `TestReasoner_AllowListEntryOutsideTheCapabilityGraphIsAStartupError` pins that.
   Its old "unclassified" case used a route that the pin no longer has unclassified. That rule
   is now covered only by the synthetic graph in `internal/domain/capabilitygraph`.

## Consequences

- The reasoner boots on the refreshed pin, and nothing it may call publishes an event.
- **Behaviour change for the fleet:** this agent no longer triggers `BacklogThresholdBreached`,
  `PathThrottled` or `LaborReassignmentFlagged`. Those events now come only from callers
  that choose to raise them: wes REST `GET /paths/{pathId}/telemetry`,
  `POST /paths/{pathId}/rebalance-decisions` and the MCP `get_*` tools. Any downstream count
  that relied on this agent's polling drops. Examples are exception-management exceptions
  opened from those events and wes's analytics report. This is intended: an advisor's poll
  frequency was never a sound source of alarms.
- Clients that read the flow-balance `missingSignals` or evidence `source` strings see
  `peek_rebalance_recommendation` where they saw `get_rebalance_recommendation`. The REST and
  MCP response shapes do not change.
- A deployment that overrides `llm.toolAllowList` with the old `get_*` entries now fails at boot
  with the reason. warehouse-infra sets no override today.
- `INCIDENTS.md` and ADRs 0004/0036 keep the old names as history.
