---
id: index
title: Architecture Decision Records
sidebar_label: About ADRs
description: Why these records exist, the template they follow, and how to propose a new one.
---

# Architecture Decision Records

An **Architecture Decision Record** captures one architecturally
significant decision: what was decided, what was going on at the time
that made the decision necessary, and what the team now has to live with
as a result. These follow the same convention every warehouse-systems
repository uses: **Michael Nygard's** lightweight format, one markdown
file per decision, numbered `0001-`, `0002-`, and so on, immutable once
accepted.

## The records

| # | Title | Status |
|---|---|---|
| [0001](./0001-warehouse-ops-agent-placement.md) | warehouse-ops-agent placement as a new, thin read-side repo | Accepted |
| [0002](./0002-micro-frontend-console-architecture.md) | Micro-frontend console architecture over per-service REST, with a thin BFF for cross-service reads | Accepted |
| [0003](./0003-console-bff-report-dashboards.md) | Console-BFF report dashboards aggregating every context's analytics endpoint | Accepted |
| [0004](./0004-llm-reasoner-behind-the-policy-layer.md) | A real LLM reasoner behind the policy layer, with MCP tools as its only actuators | Accepted (implemented for flow-balance) |
| [0005](./0005-rest-identity-static-bearer-scopes.md) | Fleet REST identity: static bearer keys with read/read-write scopes, no IdP | Superseded by [0006](./0006-fleet-wide-auth-removal.md) |
| [0006](./0006-fleet-wide-auth-removal.md) | Fleet-wide auth removal: REST OIDC and MCP static bearer keys withdrawn | Accepted (fleet-wide) |
| [0007](./0007-second-wave-outbound-mcp-clients.md) | Second-wave outbound MCP clients: order-management, labor-performance, process-path-management wired but unconsumed | Accepted |
| [0008](./0008-labor-utilization-advisory-correlation.md) | Labor-utilization advisory correlation: correlating queue depth with observed idleness | Accepted |
| [0009](./0009-explain-travel-factor.md) | explain_travel_factor: correlating a real travel-distance reading against a slow path, with no location-code auto-resolution | Accepted |
| [0010](./0010-standard-metrics-convention.md) | Standard metrics convention across the fleet | Accepted |
| [0011](./0011-reasoner-path-circuit-breaker-timeout-retry.md) | Reasoner-path resilience: circuit breaker, deadline-derived timeout, bounded retry | Accepted |
| [0012](./0012-horizontal-autoscaling-single-deployment.md) | HorizontalPodAutoscaler for the single Deployment, and switching the inbound MCP server to stateless mode | Accepted |
| [0013](./0013-warehouse-planning-mcp-client-and-capacity-outlook.md) | warehouse-planning MCP client (read tools only) and the fail-open capacity outlook in the daily brief | Accepted |
| [0014](./0014-runtime-signals-and-stranded-reservation-adoption.md) | Adoption record: GET /runtime-signals and detect_stranded_reservation (E2) | Accepted (adoption record) |
| [0015](./0015-core-flow-balance-and-daily-brief-adoption.md) | Adoption record: E1 flow-balance correlation and E3 daily brief (core use cases) | Accepted (adoption record) |
| [0016](./0016-rest-error-mapping-cors-and-strict-path-target-config.md) | REST error mapping for explain-travel-factor, GET-only CORS, and strict DAILY_BRIEF_PATH_TARGETS config | Accepted |
| [0017](./0017-empty-path-targets-is-a-config-error.md) | An empty DAILY_BRIEF_PATH_TARGETS list is a startup config error | Accepted |
| [0018](./0018-mcp-tool-error-slug-classification.md) | Classify upstream MCP tool rejections by the fleet's slug convention (validation slug → 400, else 502) | Accepted |
| [0019](./0019-network-inventory-planning-transfer-watch.md) | Read-only transfer watch over network-inventory-planning (stuck-transfer triage, transfer status, network imbalance) | Accepted |
| [0020](./0020-product-master-mcp-client-and-master-data-gaps.md) | product-master MCP client (read-only, schema-pinned) and the master-data gaps report | Accepted |
| [0021](./0021-inbound-receiving-mcp-client-and-inbound-outlook.md) | inbound-receiving MCP client (read-only, schema-pinned) and the inbound outlook | Accepted |
| [0022](./0022-godog-bdd-acceptance-tests.md) | godog/Gherkin acceptance tests as executable specification | Accepted |
| [0023](./0023-skip-mcp-clients-without-an-endpoint.md) | Build an upstream MCP client only when its endpoint is set | Accepted |
| [0024](./0024-slot-plan-watch-promise-health-and-ppm-client-removal.md) | slotting-optimization client + slot-plan watch and order-management promise health in the daily brief (fail-open); process-path-management client removed | Accepted |
| [0025](./0025-network-fleet-mcp-clients.md) | Twelve more outbound MCP clients: the retail-network fleet and two WMS contexts, wired per ADR 0023 and pinned to each upstream's published registry golden | Accepted |
| [0026](./0026-network-outlook-and-process-path-client.md) | Network order/node outlooks composed over the ADR-0025 clients (per-section fail-open degradation); the thirteenth client process-path-management re-added, golden-pinned and chart-rendered | Accepted |
| [0027](./0027-act-slice-human-confirmed-work-release.md) | The act slice: human-confirmed (propose → approve, HMAC confirmation token) release of the next work unit, delegated to the wes-work-planning A2A agent; REST-only, never MCP, never the LLM; the zero-write guarantee narrowed to exactly this slice and re-pinned by tests | Accepted |
| [0027](./0027-seller-inbound-mcp-client.md) | The fourteenth read-only MCP client (seller-inbound, four tools) golden-pinned and chart-rendered; wired, not yet consumed | Accepted |
| [0028](./0028-advisory-exception-context-on-release-proposals.md) | Advisory exception context on release proposals: a second, read-only A2A client asks exception-management what is open before a human approves; never gates, alters or persists anything; `EXCEPTION_MANAGEMENT_A2A_URL`, opt-in | Accepted |
| [0029](./0029-labor-reallocation-act-slice.md) | Labor reallocation act slice (act slice #2): a pure policy ranks at most three moves from workforce-management's own readings; propose → approve (HMAC token bound to one move) delegates ONE move to the workforce-management `assign_labor` A2A skill with `proposalId`, `approvedBy`, `agentId`; REST-only, never MCP, never the LLM; token-less `labor_reallocation_outlook` (authority L2); zero-write guarantee re-pinned for exactly two slices | Accepted |
| [0030](./0030-act-slice-idempotency-key-store.md) | Idempotency-Key on every act POST (fleet REST guideline: 400 required/invalid, 409 reused, replay with `Idempotency-Replayed`, 2xx/4xx stored, 5xx never), kept in a process-local, 24 h, 2048-answer store beside the used-nonce set; removes the api-lint grandfathering | Accepted |
| [0031](./0031-approvals-route-replaces-the-approve-verb.md) | `POST /labor-reallocation/proposals/{proposalId}/approvals` replaces the `/approve` verb route; the old path stays as a keyless deprecated alias (`Deprecation`, `Sunset` 2027-02-10, `Link` successor-version) outside the OpenAPI contract | Accepted |
| [0032](./0032-yard-mcp-clients-dock-scheduling-and-yard-management.md) | Two read-only MCP clients for the yard services (dock-scheduling 7 of 14 tools, yard-management 10 of 21), pinned to their verbatim registry goldens with a read/write split; off until an endpoint is set; the reasoner allow-list is held to the pinned reads; wired, not yet consumed; every yard write stays human-approved (D-Y4) | Accepted |
| [0033](./0033-act-problem-types-have-a-replay-class.md) | Every act problem type declares a replay class (FINAL, OUTCOME, RETRYABLE) on its catalogue entry; the middleware stores 2xx, FINAL and OUTCOME answers and releases the key for RETRYABLE ones; the approvals' post-consume peer refusals are the fleet's first real OUTCOME entries | Accepted |
| [0034](./0034-wes-edge-watch-pick-face-replenishment-and-task-interleaving.md) | The WES-edge watch consumes the two remaining ADR-0025 WMS-edge clients: one optional `wesEdgeWatch` daily-brief section reads pick-face-replenishment's open replenishment requests (count by priority, oldest pending age) and task-interleaving's hint lifecycle counts; each half independently fail-open (nil port = half absent, unreachable upstream = explicit `unavailable` lines); no new route, tool, env var or port surface — partially supersedes 0025's wired-but-unconsumed posture for the two WMS contexts | Accepted |
| [0035](./0035-yard-and-dock-slice.md) | Yard and dock slice (act slice #3): the dock-scheduling and yard-management MCP clients feed a ranked `yard_dock_brief` (appointments at risk with doors and trailers, dwell outliers, holds blocking moves; `GET /yard-dock-brief`, `get_yard_dock_brief` L1) and a deterministic `propose_reschedule_appointment` (token-less L2, the shadow stage); propose → approve (HMAC token bound to appointment, door, window and version) delegates ONE reschedule to dock-scheduling's `book_or_reschedule_appointment` A2A skill (`DOCK_SCHEDULING_A2A_URL`); REST-only write; A2A client allow-list grows from three to four; zero-write guarantee re-pinned for exactly three slices | Accepted |
| [0036](./0036-reasoner-allow-list-held-to-the-capability-graph.md) | The reasoner's `LLM_TOOL_ALLOWLIST` is held at startup to the pinned fleet capability graph (the Agentic coordination model's routing table): a tool the catalogue does not know, or one needing a human or envelope confirmation, aborts boot; an unclassified tool needs an explicit exception that can only shrink | Accepted |
| [0037](./0037-control-envelope-on-delegation.md) | The control envelope on delegation: every A2A ask carries the goal's id, hop and deadline in message metadata and on the span, and is refused before the wire by the two-hop limit, the deadline, the repeat guard or the peer breaker (3 failures in 60 s, half-open after 30 s) | Accepted |
| [0038](./0038-shadow-sampler-and-genai-telemetry.md) | Shadow sampler and GenAI telemetry for the reasoner: `gen_ai.client.token.usage` and `gen_ai.client.operation.duration` per Anthropic call (bounded `error.type`), the model resolved once and logged at boot, `trigger=request|sampler` on the arbitration and agreement counters, and an `LLM_MODE=shadow`-only sampler that asks flow balance for each configured path target plus the daily brief every `LLM_SHADOW_SAMPLE_INTERVAL` (default 15m, at least 1m), each sample its own control-envelope goal bounded by `LLM_TIMEOUT`, answers discarded | Accepted |
| [0039](./0039-reasoner-evaluation-suites.md) | Reasoner evaluation suites: a deterministic prompt-injection / hostile-model suite (`TestInjection*`, scripted hostile model through the real adapter, tool invoker and flow-balance use case) in the blocking `evals-tests` job; a nightly real-model evaluation (`model-evals.yml`, build tag `modeleval`, 32 cases, k=3, pass@k and pass^k, not a PR gate); unknown-tool refusals logged and traced, a 1000-character rationale cap, and a rationale echoing the system prompt or an injection marker refused | Accepted |
| [0040](./0040-reasoner-reads-wes-through-peek-queries.md) | The LLM reasoner reads wes-work-planning only through its side-effect-free `peek_backlog_telemetry` (L1) and `peek_rebalance_recommendation` (L2) queries, never through the event-publishing `get_*` commands (L3). The deterministic client deliberately keeps the `get_*` commands until wes-work-planning samples itself. The capability-graph pin is refreshed from warehouse-docs#216, and `reasonerPendingClassification` is empty | Accepted |
| [0041](./0041-scheduled-shift-id-next-to-the-legacy-shift-id.md) | The optional `scheduledShiftId` (workforce-scheduling's shift id) is adopted next to the legacy `shiftId` on the labor-reallocation proposals and the `labor_reallocation_outlook` tool: echoed, omitted when absent, validated like every caller id, and never sent to workforce-management, whose pinned `get_staffing_gap` and `assign_labor` do not accept it. Every other `shiftId` stays as it is, with the reason and the follow-ups recorded | Accepted |
| [0042](./0042-observability-standard-v2.md) | Observability standard v2: error classes instead of error text on logs and spans, probes excluded, a span for refused MCP calls | Accepted |

## Proposing a new one

1. Copy the most recent record and renumber it. Numbers are never reused,
   even if a record is later withdrawn.
2. Write the **Context** first, and write it neutrally.
3. Write **Consequences** honestly, including the ones you dislike.
4. Open it as `Proposed`. Flip it to `Accepted` when it is agreed, or
   leave it `Proposed` and supersede it later if the discussion goes
   elsewhere.
5. Add it to the table above and to `sidebars.ts`.

See [facility-layout's ADR index](https://iqvo.github.io/facility-layout/docs/adr)
for the fuller template rationale this convention is copied from.
(`facility-layout`'s `docusaurus.config.ts` now publishes under
`iqvo.github.io`, like this repo's.)
