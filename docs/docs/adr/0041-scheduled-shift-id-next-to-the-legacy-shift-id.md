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

The peer's tool shapes, read from workforce-management `origin/develop` (`0bcb779`; the shape is
unchanged since `f9d5600`, where it was first read). Nothing pins them: the producer publishes no
input or output schema for these tools, so this agent's stand-in structs are **mirrored** by hand
from its `tools.go` and `mapping.go`, and a weekly drift check compares the mirror with the
producer's develop (see the contract tests below):

- `get_staffing_gap` takes `siteCode` (or the deprecated `buildingId`), `shiftId` and `pathId`, and
  answers `buildingId`, `shiftId`, `pathId`, `plannedHeads`, `activeHeads`, `understaffed`, optional
  `siteCode`. The SDK serves a closed schema (`additionalProperties: false`): an unknown optional
  argument is **refused**. It has no scheduled-shift argument or member.
- `assign_labor` (A2A) takes `associateId`, `pathId` and the optional `proposalId`, `approvedBy`,
  `agentId`. It states no shift at all.
- Its tool registry golden has no schema (a TSV of name, read-only, destructive, authority), and
  neither it nor any other registry the agent consumes changed in a way that touches a shift id, so
  the capability-graph pin is **not** refreshed here. (This agent's own copy of that golden still has
  three columns; the authority column lives in the capability-graph pin.)

Language convention: this repository's REST bodies, query parameters, MCP arguments and results,
and workforce-management's `get_staffing_gap` and `assign_labor` that it calls, are camelCase
(`shiftId`, `siteCode`, `toPathId`). Some other peers it calls are not (warehouse-planning's
`window_start`), but none of them carries a shift id here. The new member is therefore
`scheduledShiftId` and **only** that spelling: the snake_case `scheduled_shift_id` is the name in the
Kafka and workforce-scheduling contracts, which this repository neither consumes nor serves. A caller
that copies the fleet name onto this agent gets a `400` (`invalid JSON body: json: unknown field`) on
REST and a schema rejection on MCP; a test pins both, and the OpenAPI description says so. No alias
is accepted, so the contract does not widen.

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
| 7 | `internal/adapters/outbound/mcpclient/workforce_management.go:26` and `:39` the two `get_staffing_gap` calls | leaves (MCP to workforce-management) | pass-through | unchanged: the peer's closed schema refuses an unknown argument |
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
   serves the closed `get_staffing_gap` schema mirrored from workforce-management refuses a call carrying it
   and accepts every read the agent makes; and the BDD scenario asserts the peer was asked about
   `WH1/S1` only. When workforce-management's own change accepts the argument, the stand-in's
   mirror struct is refreshed from its `origin/develop` and a follow-up decides whether a read
   should prefer the new key.
3. **Validation is the route's own policy for a caller-supplied id**, not a new one. The agent
   rejects unknown fields and validates every id that reaches a log, a span or an event: a value
   that is padded, longer than 128 runes, or contains a control character is a `400` on REST and a
   tool error on MCP, with the field name in the message, and mints no token. Omitting the member
   and sending an empty string are the same on both surfaces. A JSON `null` is the same on **REST
   only**: over MCP the property is a plain optional string, exactly like the existing `fromPathId`,
   so a `null` is a tool error and a caller omits it or sends an empty string (the input schema is
   deliberately not widened to accept `null`; a test pins the tool error). The value is **opaque**: no UUID or version-7
   shape is required, because the agent is not its authority. This is the stricter reading of "a
   malformed optional field never stops a message the legacy fields would accept": these routes are
   synchronous requests whose policy is to refuse a malformed id, not stream consumers that must
   not park on one, and a caller who sends the field is expected to send it well. The echo is
   byte-exact: the agent never lower-cases, trims or normalises the id (tests with mixed-case and
   multibyte ids at use case, REST and MCP level).
   The `Idempotency-Key` fingerprint is byte-level (ADR 0030, a hash of the raw body): "the same as
   omitting it" describes the answer, not the key, so under one key the omitted member, `""` and
   `null` are three different requests and the second and third are a `409 idempotency-key-reused`.
4. **Keys stay keys.** The sampler's de-duplication (row 12), the daily brief's per-target
   staffing read (row 11) and every other `shiftId` that selects a peer's plan are unchanged.
5. **Not adopted, with the reason** (rows 8, 9, 11, 15): the flow-balance query and the
   release-next-work proposal accept a shift id only to forward it to `get_staffing_gap`, and
   neither answer echoes it, so accepting `scheduledShiftId` there would be an argument that does
   nothing; `DAILY_BRIEF_PATH_TARGETS` is static deployment configuration, while a scheduled shift
   is minted per day, so a configured value would be wrong tomorrow. Each is a recorded follow-up,
   not a gap to close with a dropped argument.
6. **The confirmation token does not bind it.** The token seals associate, from-path and to-path
   (and a nonce and expiry) only; it never held `siteCode` or `shiftId` either, binding the optional
   alias alone would be stricter than the key beside it, and a new member would change the bytes of
   every legacy token still in flight at deploy. If a later change ties a proposal to a shift, it
   binds `siteCode`, `shiftId` and the scheduled id together under a new token arity with a
   one-release dual accept.
7. **No change to authority.** `labor_reallocation_outlook` stays L2 and read-only; the propose and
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
  enforcing the mirrored argument set refuses the argument and accepts the agent's reads.
- `internal/adapters/outbound/mcpclient/workforce_management_mirror_drift_test.go`: the comparison
  of the mirror's json tags, optionality and types with the producer's `staffingGapInput` and
  `staffingGap` is unit-tested on fixtures in `make test`; the live comparison against
  workforce-management's develop is opt-in (`PIN_DRIFT=1`, needs `gh`) and runs as a step of the
  weekly `scheduled.yml` drift job, next to the capability-graph pin, and never in `make check`.
- `internal/application/usecases/labor_reallocation_scheduled_shift_test.go` and four
  scenarios in `features/labor_reallocation.feature`.

## Follow-ups (recorded, not done here)

Order matters: each step needs the one before it.

- **Owner and trigger.** The owner is the work item that tracks workforce-management's change
  adding `scheduledShiftId` to `get_staffing_gap`. The trigger is that change **merging to
  develop**, not someone noticing: the weekly drift step above fails as soon as the producer's
  `staffingGapInput` or `staffingGap` gains a property, and the same merge-watching step that lands
  the producer change opens the follow-up item for this repository.
- **A. Forwarding.** When workforce-management ships `scheduledShiftId` on `get_staffing_gap` (tool
  input, tool output and the A2A skill), refresh the mirror structs from its `tools.go` and
  `mapping.go`, then let the staffing port send the new id **only when the peer's `tools/list`
  schema advertises it** (a capability probe), and otherwise keep sending `shiftId` alone. Deploy
  order: the peer first, this agent second; never send an argument an old peer refuses. Once the
  peer's answer echoes `scheduledShiftId`, a join between a proposal and a shift prefers it and falls
  back to `(siteCode, shiftId)`; today there is nothing to join, because the agent keeps no copy fed
  by workforce-scheduling events and no contract it consumes carries both ids.
- **B. Other entry points**, only after A: the flow-balance `GET`, `get_flow_balance_exception` and
  the release-next-work proposal accept `scheduledShiftId` and forward it (they have nothing to
  echo).
- **C. Daily-brief targets** stay as they are: static per-deployment configuration, while a
  scheduled shift is minted per day. Revisit only if the brief starts echoing a shift id.
- **D. Keys and retirement.** The shadow sampler's key stays `(building, shift, path)`. Retiring
  `shiftId` is a later per-repository decision and is not part of this change.

## Consequences

- A caller that knows the scheduled shift can state it once and read it back next to `shiftId`
  in a proposal, which lets a console correlate a proposal with the shift it shows.
- Nothing changes for a caller that does not send it: same bodies byte for byte, same reads, same
  tokens.
- The agent stays honest about what it cannot verify: the id is carried, never trusted, never used
  to choose a plan and never sent where the peer's contract would refuse it.
