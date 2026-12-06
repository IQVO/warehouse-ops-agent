---
id: 0036-reasoner-allow-list-held-to-the-capability-graph
title: "0036 — The reasoner's allow-list is held to the fleet capability graph: every entry must resolve to a route that needs no confirmation"
sidebar_label: "0036 · allow-list held to the capability graph"
description: "LLM_TOOL_ALLOWLIST is checked at startup against the pinned agent-capability-graph.json, the Agentic coordination model's routing table: a tool the catalogue does not know, or one that needs a human or envelope confirmation, aborts boot; an unclassified tool needs an explicit exception that can only shrink"
---

# ADR 0036: The reasoner's allow-list is held to the fleet capability graph

## Status

Accepted (2026-12-05). Extends [ADR 0004](./0004-llm-reasoner-behind-the-policy-layer.md)
(the model's only actuators are allow-listed MCP read tools) and
[ADR 0032](./0032-yard-mcp-clients-dock-scheduling-and-yard-management.md) (the yard
allow-list is held to each upstream's pinned read set). It is phase 1 of the fleet's
Agentic coordination model (warehouse-docs, `docs/architecture/agentic-coordination.md`),
whose phase 0 landed there as PR #207: the catalogue generator emits the capability
graph and this agent is the model's supervisor.

## Context

ADR 0032's check is hand-pinned per upstream in Go (`readOnlyReasonerUpstreams`) and
covers two of the seven reasoner sessions. For the other five the allow-list is only
shape-checked (`<upstream>/<tool>`): a typo or a write tool is offered to the model and
fails at discovery, not at boot. The fleet now generates one catalogue of every MCP tool
and A2A skill with its authority level (AS-1) and, since the coordination model, a
capability graph derived from it: one route per tool with `confirmation` `none` (L1, L2),
`human` (L3), `envelope` (L4) or `unclassified` (no level yet). The supervisor's first
obligation under that model is to route nothing the graph does not admit.

Two facts the graph makes visible on 2026-12-05: four of the five default allow-list
entries are `unclassified`, because the AS-1 wave has not reached wes-work-planning or
fulfillment-execution; and wes-work-planning declares `get_backlog_telemetry` and
`get_rebalance_recommendation` with `ReadOnlyHint: false`.

## Decision

1. `internal/adapters/outbound/mcpclient` pins warehouse-docs'
   `docs/architecture/agent-capability-graph.json` byte-identical
   (`testdata/agent-capability-graph.json`, embedded in the binary) and decodes it into
   the pure `internal/domain/capabilitygraph` package. The domain owns the rules; the
   adapter owns the wire shape.
2. At startup, after the ADR 0032 check, every `LLM_TOOL_ALLOWLIST` entry must resolve to
   an MCP route of the pinned graph. `none` is admitted; `human` and `envelope` are refused
   whatever the exception list says; `unclassified` is admitted only when the entry is on
   `reasonerPendingClassification` (`cmd/agent/reasoner_graph.go`). A refusal aborts boot
   with the entry and the reason in the error (startup error 6).
3. The exception list can only shrink. `TestReasonerPendingClassification_IsStillNeeded`
   fails when the pin shows an entry as classified or gone, and every pending entry must
   be on the default allow-list.
4. Every upstream with a reasoner session must have MCP routes in the pin
   (`TestReasonerSessions_EveryUpstreamHasRoutesInThePinnedGraph`): a context missing from
   the catalogue is a catalogue gap, never a blind spot.
5. `scripts/pin_capability_graph.py` refreshes the pin; the weekly drift job runs
   `PIN_DRIFT=1` and fails while the pin is behind warehouse-docs main.

## Consequences

- The model can no longer be offered a tool the fleet catalogue does not classify as a
  read, by a configuration mistake or by an upstream that re-tags a tool: the failure is
  at boot, named.
- Four default entries depend on the exception list until the AS-1 wave tags
  wes-work-planning and fulfillment-execution. For the two wes-work-planning reads the
  producer must first correct `ReadOnlyHint` (the catalogue's authority gate refuses an
  L1 or L2 write tool); until then they stay admitted by exception only, exactly as they
  were admitted before this ADR.
- A catalogue that renames or removes a tool this agent allow-lists turns the next pin
  refresh into a boot error: the refresh is the review moment, in the same PR train.
- Nothing changes for the deterministic path, the act slices or the tool invoker at run
  time: this is a startup gate, not a per-call check.
