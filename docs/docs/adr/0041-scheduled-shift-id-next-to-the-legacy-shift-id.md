---
id: 0041-scheduled-shift-id-next-to-the-legacy-shift-id
title: "0041 — The optional scheduledShiftId travels next to the legacy shiftId: echoed on the labor-reallocation proposals, never sent to a peer that does not accept it"
sidebar_label: "0041 · scheduledShiftId beside shiftId"
description: "workforce-scheduling mints scheduled_shift_id for a scheduled shift and the fleet adds it, optional, next to every legacy shift_id. This agent adopts it as camelCase scheduledShiftId on POST /labor-reallocation/proposals and on the labor_reallocation_outlook tool (echoed beside shiftId, omitted when absent, validated like every caller id) and does NOT forward it: workforce-management's get_staffing_gap and assign_labor do not accept it, so every read stays keyed by shiftId. Every other place the agent handles a shift id is listed with the reason it is unchanged, and the follow-ups (a join by the new key, retiring shiftId) are recorded."
---

# ADR 0041: The optional `scheduledShiftId` travels next to the legacy `shiftId`

## Status

Accepted (2026-12-24). Additive to [ADR 0029](./0029-labor-reallocation-act-slice.md) (the
labor-reallocation slice); leaves [ADR 0027](./0027-act-slice-human-confirmed-work-release.md),
[ADR 0015](./0015-core-flow-balance-and-daily-brief-adoption.md) and every authority level
unchanged. Follows the fleet decision of workforce-scheduling's ADR 0002 (the `scheduled_shift_id`
key and its additive migration).

## Context

workforce-scheduling mints `scheduled_shift_id` (a lower-case UUIDv7 string, opaque, immutable)
when a scheduled shift is created. During the adoption window every contract that carries the
legacy `shift_id` gains an OPTIONAL `scheduled_shift_id` beside it; producers fill both while the
legacy value is accepted, consumers prefer the new key and fall back to the legacy one. Retiring
`shiftId` is a later decision per repository and is not part of this change.

This agent is an MCP and A2A **client** of workforce-management and has no Kafka producer or
consumer, so it receives a `scheduledShiftId` from nobody upstream: the only source is a caller of
its own REST routes or MCP tools. It must never invent one and must never call workforce-scheduling
(there is no sibling-to-sibling REST or MCP between those contexts).

The peers' pinned tool shapes, read from workforce-management `origin/develop` (`f9d5600`):

- `get_staffing_gap` takes `siteCode` (or the deprecated `buildingId`), `shiftId` and `pathId`, and
  answers `buildingId`, `shiftId`, `pathId`, `plannedHeads`, `activeHeads`, `understaffed`, optional
  `siteCode`. The SDK serves a closed schema (`additionalProperties: false`): an unknown optional
  argument is **refused**. It has no scheduled-shift argument or member.
- `assign_labor` (A2A) takes `associateId`, `pathId` and the optional `proposalId`, `approvedBy`,
  `agentId`. It states no shift at all.
- Its tool registry golden has no schema (a TSV of name, read-only, destructive, authority), and
  neither it nor any other registry the agent consumes changed in a way that touches a shift id, so
  the capability-graph pin is **not** refreshed here.

Language convention: this repository's REST bodies, query parameters, MCP arguments and results are
camelCase (`shiftId`, `siteCode`, `toPathId`), as are the peer tools it calls. The new member is
therefore `scheduledShiftId` here; the snake_case `scheduled_shift_id` is the name of the Kafka and
workforce-scheduling REST contracts, which this repository neither consumes nor serves.

## Where a shift id is handled today (the map)

Classification: **key** = identity, dedupe or join key; **pass-through** = forwarded to a peer;
**display** = only echoed back to the caller.

| # | Where (file:line, at the time of writing) | Direction | Class | Decision |
|---|---|---|---|---|
| 1 | `internal/adapters/inbound/http/act_labor_reallocation.go:37` request `shiftId` | enters (REST body) | key of the staffing reads, echoed | **adopt** `scheduledShiftId` (`:40`) |
| 2 | `internal/application/usecases/labor_reallocation_outlook.go:54` `LaborReallocationInput.ShiftId`, `:100` and `:118` the reads | flows | pass-through to workforce-management | unchanged; the new field sits beside it (`:55`) and is never in a read |
| 3 | `labor_reallocation_outlook.go:124` and `labor_reallocation.go:54` `ShiftId` in the outlook and the proposals | flows | display | **adopt** (`:125`, `:56`) |
| 4 | `act_labor_reallocation.go:82` response `shiftId`, `:144` | leaves (REST body) | display | **adopt** (`:85`, `:145`) |
| 5 | `internal/adapters/inbound/mcp/labor_reallocation_outlook.go:25` tool input, `:60` output, `:83` | enters and leaves (MCP) | pass-through and display | **adopt** (`:26`, `:62`, `:84`) |
| 6 | `internal/domain/policy/labor_reallocation.go:82` `ReallocationScope.ShiftId`, `:257` the `nextCheck` text | flows, leaves inside a sentence | display (the text tells a human to call `get_staffing_gap`) | unchanged: that call takes `shiftId`, so the sentence must keep naming it; legacy text stays byte-identical |
| 7 | `internal/adapters/outbound/mcpclient/workforce_management.go:26` and `:39` the two `get_staffing_gap` calls | leaves (MCP to workforce-management) | pass-through | unchanged: the pinned schema refuses an unknown argument |
| 8 | `internal/adapters/inbound/http/router_flow_balance.go:71` query `shiftId`; `internal/adapters/inbound/mcp/tools.go:190` `get_flow_balance_exception` | enters | pass-through; the answer does not echo it | not adopted (see below) |
| 9 | `internal/adapters/inbound/http/act_release_work.go:41` request `shiftId` | enters | pass-through; the proposal answer does not echo it | not adopted (see below) |
| 10 | `internal/application/usecases/flow_balance_advisory.go:102`, `:131`, `:290` and `internal/application/usecases/release_work.go:155` | flows | pass-through | unchanged |
| 11 | `internal/config/config.go:35` `PathTarget.ShiftId` (`DAILY_BRIEF_PATH_TARGETS`), `cmd/agent/main.go:235`, `usecases/dailybrief.go:26`, `:172`, `:210`, `domain/policy/dailybrief.go:35` | enters (deployment config), flows | pass-through, and the brief's de-duplication key | not adopted (see below) |
| 12 | `internal/application/usecases/shadow_sampler.go:76`, `:130`, `:131` | flows | **key**: the sampler asks each distinct (building, shift, path) question once | unchanged: a key stays the legacy key |
| 13 | `internal/application/usecases/labor_reallocation.go:115` the HMAC token and its proposal id | leaves | none: the token binds associate, from-path and to-path only | unchanged; no shift id is in a token, a log line, a span or a metric label |
| 14 | `internal/adapters/outbound/a2a/labor.go` `assign_labor` request | leaves (A2A) | none | unchanged: the skill states no shift |
| 15 | `evals/case.go:31` and `evals/cases/*.jsonl` | test input | pass-through to the stand-in peer | unchanged: the cases script the legacy tool |
| 16 | Kafka, CloudEvents, outbox | none | none | this repository neither produces nor consumes any |

No log line, span attribute or metric label carries a shift id today, so none gains one.

## Decision

1. **Adopt the optional `scheduledShiftId` where the agent already echoes a shift id back** (rows 1
   to 5): the labor-reallocation proposals route and the `labor_reallocation_outlook` MCP tool.
   Request side: optional, `omitempty` in the tool schema with the word "optional" in its
   description. Answer side: `scheduledShiftId,omitempty` placed right after `shiftId`, so the
   member exists only when the caller sent one, is never `null` and never `""`.
2. **Never forward it.** The staffing port and the A2A request have no scheduled-shift parameter,
   so a read is keyed by `siteCode`, `shiftId`, `pathId` exactly as before. A test pins this three
   ways: the use case's fake sees identical arguments with or without the new id; a stand-in that
   serves workforce-management's pinned closed `get_staffing_gap` schema refuses a call carrying it
   and accepts every read the agent makes; and the BDD scenario asserts the peer was asked about
   `WH1/S1` only. When workforce-management's own change accepts the argument, the stand-in's
   mirror struct is refreshed from its `origin/develop` and a follow-up decides whether a read
   should prefer the new key.
3. **Validation is the route's own policy for a caller-supplied id**, not a new one. The agent
   rejects unknown fields and validates every id that reaches a log, a span or an event: a value
   that is padded, longer than 128 runes, or contains a control character is a `400` on REST and a
   tool error on MCP, with the field name in the message, and mints no token. An empty string and a
   JSON `null` are the same as omitting the member. The value is **opaque**: no UUID or version-7
   shape is required, because the agent is not its authority. This is the stricter reading of "a
   malformed optional field never stops a message the legacy fields would accept": these routes are
   synchronous requests whose policy is to refuse a malformed id, not stream consumers that must
   not park on one, and a caller who sends the field is expected to send it well.
4. **Keys stay keys.** The sampler's de-duplication (row 12), the daily brief's per-target
   staffing read (row 11) and every other `shiftId` that selects a peer's plan are unchanged.
5. **Not adopted, with the reason** (rows 8, 9, 11, 15): the flow-balance query and the
   release-next-work proposal accept a shift id only to forward it to `get_staffing_gap`, and
   neither answer echoes it, so accepting `scheduledShiftId` there would be an argument that does
   nothing; `DAILY_BRIEF_PATH_TARGETS` is static deployment configuration, while a scheduled shift
   is minted per day, so a configured value would be wrong tomorrow. Each is a recorded follow-up,
   not a gap to close with a dropped argument.
6. **No change to authority.** `labor_reallocation_outlook` stays L2 and read-only; the propose and
   approve routes stay REST-only and human-gated; the tool registry gains one optional input
   property and one optional output property. The capability graph pin is untouched.

## Contract tests that hold both fields during the window

- `internal/adapters/inbound/http/act_labor_reallocation_scheduled_shift_test.go`: the legacy-only
  answer is byte-identical to a golden captured from `origin/develop` before the change
  (`testdata/labor_reallocation_proposals_legacy.golden.json`, token and proposal id masked); the
  answer with the field is that golden plus one member right after `shiftId`; empty string, `null`
  and a missing key all omit it; malformed values are `400`s without a token; the peer's reads are
  identical with and without it.
- `internal/adapters/inbound/mcp/labor_reallocation_outlook_scheduled_shift_test.go` and the
  regenerated `tool_registry.golden.json`: optional in the input and output schemas, a legacy answer
  has exactly its old members.
- `internal/adapters/outbound/mcpclient/workforce_management_scheduled_shift_test.go`: the stand-in
  enforcing the pinned argument set refuses the argument and accepts the agent's reads.
- `internal/application/usecases/labor_reallocation_scheduled_shift_test.go` and four
  scenarios in `features/labor_reallocation.feature`.

## Follow-ups (recorded, not done here)

1. **A join by the new key.** The agent keeps no copy fed by workforce-scheduling events and no
   contract it consumes carries both ids, so there is nothing to join today. If it ever reads the
   roster or the coverage events, or workforce-management's `get_staffing_gap` echoes a
   `scheduledShiftId`, the join between a proposal and a shift should prefer `scheduledShiftId`
   and fall back to `(siteCode, shiftId)`; that decision belongs in the ADR that adds the read.
2. **Forwarding.** When workforce-management's `get_staffing_gap` accepts `scheduledShiftId`, refresh
   the stand-in's mirror struct and the golden from its `origin/develop`, then decide whether the
   staffing port prefers the new key. Until then the agent must not send it.
3. **Flow balance, release-next-work and the daily brief** (row 8, 9, 11): adopt the field when a
   peer accepts it or when their answers echo a shift id.
4. **Retiring `shiftId`** is a later per-repository decision and is not part of this change.

## Consequences

- A caller that knows the scheduled shift can state it once and read it back next to `shiftId`
  in a proposal, which lets a console correlate a proposal with the shift it shows.
- Nothing changes for a caller that does not send it: same bodies byte for byte, same reads, same
  tokens.
- The agent stays honest about what it cannot verify: the id is carried, never trusted, never used
  to choose a plan and never sent where the peer's contract would refuse it.
