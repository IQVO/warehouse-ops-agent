---
id: 0037-control-envelope-on-delegation
title: "0037 — The control envelope on delegation: every A2A ask carries the goal's id, hop and deadline, and is refused by the hop limit, the deadline, the repeat guard or the peer breaker before it reaches the wire"
sidebar_label: "0037 · control envelope on delegation"
description: "The code half of the fleet rule's control envelope (Agentic coordination model, phase 2): a pure internal/domain/controlenvelope, enforced once in the A2A transport for all four clients, stamped on the span and in the message metadata"
---

# ADR 0037: The control envelope on delegation

## Status

Accepted (2026-12-05). Implements the control-envelope paragraph of the fleet rule
`a2a.md` (warehouse-docs PR #208, Agentic coordination model phase 2) on this agent's
delegations. Extends [ADR 0027](./0027-act-slice-human-confirmed-work-release.md),
[ADR 0029](./0029-labor-reallocation-act-slice.md) and
[ADR 0035](./0035-yard-and-dock-slice.md) (the three delegations) and
[ADR 0036](./0036-reasoner-allow-list-held-to-the-capability-graph.md) (the supervisor's
routing gate). The reasoner's tool-call budget is a separate slice.

## Context

The fleet rule now says a goal carries a goal id, a hop count, a deadline and a
tool-call budget in message metadata; at most two delegation hops; a peer circuit
breaker at three consecutive failures in sixty seconds, half-open after thirty; never
the same skill with the same arguments to the same peer twice within a goal; and
`warehouse.goal.id` with `warehouse.goal.hop` on every span. None of that existed in
code: the four A2A clients (`release_next_work`, exception context, `assign_labor`,
`book_or_reschedule_appointment`) went through one transport, `peer.ask`, with a
span per skill and no memory of the goal they belonged to.

## Decision

1. `internal/domain/controlenvelope` (pure): the envelope, the policy defaults
   (`MaxHops` 2, `ToolBudget` 12, `GoalDeadline` five minutes), `ForDelegation`
   (one hop more, refused at the limit), `Remaining`/`Expired`, `AdmitToolCall`
   (the budget), the repeat guard (`RepeatKey` over peer, skill and canonical JSON of
   the arguments; `Seen`/`Record`) and `Metadata`, the wire form.
2. The transport enforces it once, in `peer.doAsk`, so all four clients get it: the
   hop limit and the deadline refuse the call before the wire; the repeat guard
   refuses an identical call within the goal; the call context is capped at the
   remaining time; the message metadata carries goal id, hop and deadline; a per-peer
   `gobreaker` (3 consecutive failures in 60 s, half-open after 30 s, one probe)
   wraps the wire call, and an open breaker refuses without a request.
3. The envelope travels in the context (`a2a.WithEnvelope`); a caller that passes
   none gets a fresh root goal per ask, so every delegation carries it from day one.
   The act slices can pass the proposal id as the goal id in a follow-up without
   touching the transport.
4. The `a2a.skill` span carries `warehouse.goal.id` and `warehouse.goal.hop` (the
   delegation's hop) and `warehouse.peer.circuit=open` when the breaker refused.

## Consequences

- A delegation can no longer run past its goal's deadline or repeat itself; both are
  typed unreachable errors the ports already classify, so the act slices answer the
  caller as they do for any peer failure.
- Three transport failures to one peer within a minute stop every further ask to it
  for thirty seconds; a peer problem (a business refusal) never trips the breaker.
- `resilience.ReadyToTrip` (five failures, error-rate leg) stays the LLM client's
  condition; the peer breaker has its own, per the rule. Breaker state metrics for
  the peer breakers are not wired yet.
- The tool-call budget is enforced on the reasoner's invoker in a separate slice; the
  envelope's `AdmitToolCall` is ready and tested.
