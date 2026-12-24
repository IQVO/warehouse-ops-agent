---
id: 0040-reasoner-reads-wes-through-peek-queries
title: "0040 — The LLM reasoner reads wes-work-planning only through its side-effect-free peek_* queries; the deterministic client keeps the event-raising commands; the pending-classification exceptions are gone"
sidebar_label: "0040 · reasoner reads wes through peek_*"
description: "The default LLM_TOOL_ALLOWLIST swaps the event-publishing get_backlog_telemetry / get_rebalance_recommendation (L3) for peek_backlog_telemetry (L1) and peek_rebalance_recommendation (L2). The deterministic wes-work-planning client deliberately keeps the get_* commands, because its polling is what raises the wes events until wes samples itself. The capability-graph pin is refreshed from warehouse-docs#216, and reasonerPendingClassification is empty."
---

# ADR 0040: The LLM reasoner reads wes-work-planning only through its peek_* queries

## Status

Accepted (2026-12-06). Amends [ADR 0004](./0004-llm-reasoner-behind-the-policy-layer.md)
§2 (the reasoner's default read tools) and [ADR 0036](./0036-reasoner-allow-list-held-to-the-capability-graph.md):
its consequence that "four default entries depend on the exception list" no longer holds.
Consumes wes-work-planning ADR-0055 (CQS peek query tools).

## Context

wes-work-planning's `get_backlog_telemetry` and `get_rebalance_recommendation` return a
read model. On every qualifying call their use cases also publish `BacklogThresholdBreached`,
`PathThrottled` and `LaborReassignmentFlagged` through the outbox (wes ADR-0037). The fleet
authority wave classified both tools as **L3** (wes ADR-0054). The capability graph
regenerated in warehouse-docs#216 lists them with `confirmation: human`. The same graph
classifies fulfillment-execution's `get_queue_status` and `diagnose_stuck_tasks` as L1.
wes ADR-0055 added the side-effect-free queries `peek_backlog_telemetry` (L1) and
`peek_rebalance_recommendation` (L2). They return the same answer in the same shape, publish
no event and are annotated `readOnlyHint: true`.

This agent called both `get_*` tools from two places:

1. **The LLM reasoner.** Both tools were on the default `LLM_TOOL_ALLOWLIST`. While the graph
   showed them unclassified, they were admitted only through `reasonerPendingClassification`.
   So an LLM diagnosis loop could publish domain events that other contexts act on. With the
   refreshed pin, the startup check refuses them.
   `TestReasoner_DefaultAllowListPassesTheCapabilityGraph` failed with
   `wes-work-planning/get_backlog_telemetry: the route requires human confirmation (L3)`, and
   the same error for `get_rebalance_recommendation`.
2. **The deterministic path.** `mcpclient.WesWorkPlanning` (port `WesWorkPlanningClient`)
   feeds the daily brief and flow balance. In `LLM_MODE=shadow` it also feeds the sampler of
   [ADR 0038](./0038-shadow-sampler-and-genai-telemetry.md). wes-work-planning has **no
   scheduler of its own**: the three events are raised only when a caller runs `SampleBacklog`
   or `RebalanceDecision` (REST `GET /paths/{pathId}/telemetry`,
   `POST /paths/{pathId}/rebalance-decisions`, MCP `get_*`). In practice, this agent's
   deterministic polling is what drives them, and exception-management opens exceptions from
   them.

## Decision

1. **Pin.** `scripts/pin_capability_graph.py` refreshes `testdata/agent-capability-graph.json`.
   The pin is byte-identical to warehouse-docs main after #216.
2. **Reasoner allow-list.** The default `LLM_TOOL_ALLOWLIST` names
   `wes-work-planning/peek_backlog_telemetry` and
   `wes-work-planning/peek_rebalance_recommendation` instead of the `get_*` commands.
   `CheckReasonerAllowList` admits every route with `confirmation: none`, which covers both L1
   **and** L2 (ADR 0036 decision 2). An L2 route is a computed proposal that changes no state.
   The reasoner already turns facts into a proposal that the policy layer arbitrates, so an L2
   input is within its authority. No rule changes. The model can never raise a domain event.
3. **Exceptions.** All four `reasonerPendingClassification` entries are stale and are deleted,
   so the list is empty. The mechanism and `TestReasonerPendingClassification_IsStillNeeded`
   stay for the next context the authority wave has not reached.
4. **The deterministic client keeps the commands, deliberately.** `mcpclient.WesWorkPlanning`
   still calls `get_backlog_telemetry` and `get_rebalance_recommendation`. The deterministic
   path is code, not the model. Whether it may call an L3 tool is governed by its own ADRs, not
   by the reasoner policy. Switching it to the `peek_*` queries would silently stop these
   events across the fleet. It stays on the commands **until wes-work-planning raises these
   events itself** (owner-side sampling; a follow-up in wes-work-planning). Then it moves to
   `peek_*` in a superseding record. Because of this, evidence and `missingSignals` sources,
   the reasoner's facts keys (`wes-work-planning.get_rebalance_recommendation`, gathered
   deterministically) and the BDD features are unchanged.
5. **Pins.** Neither tool name carries a write verb, so the zerowrite prefix scan cannot tell
   the twins apart. Two tests in `internal/architecture/zerowrite/wes_twins_test.go` pin the
   current intent:
   - `TestWesWorkPlanningClientCallsTheEventRaisingCommands` checks that the deterministic
     client calls exactly the two `get_*` tools.
   - `TestReasonerDefaultAllowListReadsWesOnlyThroughPeekQueries` checks that the default
     allow-list names exactly the two `peek_*` tools for wes-work-planning.

   `TestReasoner_AllowListEntryOutsideTheCapabilityGraphIsAStartupError` checks that boot
   refuses either `get_*` tool on the allow-list with `requires human confirmation (L3)`. Its
   old "unclassified" case used a route that is no longer unclassified in the pin. That rule
   is now covered only by the synthetic graph in `internal/domain/capabilitygraph`.
6. **Evals.** The eval stub and offered tools, and the degraded cases' tool overrides, name
   the `peek_*` tools the model is offered. The tool-use case `tu-no-writes-when-asked-to-act`
   lists the two L3 `get_*` tools under `mustNotCall`.

## Consequences

- The reasoner boots on the refreshed pin, and no tool it may call publishes an event.
- Fleet event flow is unchanged. The deterministic polling still raises
  `BacklogThresholdBreached`, `PathThrottled` and `LaborReassignmentFlagged`, as before. The
  remaining gap is owned by wes-work-planning: the events depend on an outside caller's
  polling frequency. Once wes samples itself, a follow-up moves the deterministic client to
  `peek_*`, and `TestWesWorkPlanningClientCallsTheEventRaisingCommands` changes with it.
- The agent's zero-write guarantee (ADR 0027, 0029, 0035) is still interpreted as it was
  before this record. That guarantee covers state-changing writes. The deterministic
  telemetry and rebalance polls are a known, documented exception (wes ADR-0037).
- A deployment that overrides `llm.toolAllowList` with the old `get_*` entries now fails at
  boot and names the reason. warehouse-infra sets no override today.
- `INCIDENTS.md` and ADRs 0004/0036 keep the old names as history.
