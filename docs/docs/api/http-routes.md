---
id: http-routes
title: HTTP routes
sidebar_label: HTTP routes
description: Every HTTP route the warehouse-ops-agent router registers, with its parameters, response shape, status codes and the upstream calls it fans out to.
---

# HTTP routes

This page lists every route that `internal/adapters/inbound/http/router.go`
registers. The machine-readable contract is `apis/openapi.yaml`
(Spectral-linted in CI's `api-lint` job); the REST reference generated from
it sits next to this page in the sidebar (*REST reference (generated)*), and
CI's `docs-api-drift` job fails when that generated reference is stale. This
page and the shorter [API surface](../api-surface.md) summary add the prose
the spec does not carry (upstream fan-out, degradation). If any of them
disagrees with the router, the router is correct.

## Conventions shared by every route

| Topic | Behaviour (source) |
|---|---|
| Listener | One `net/http` server on `AGENT_ADDR` (default `:8095`) serves every REST route and the MCP endpoint (`cmd/agent/main.go`, `serveAgent`). In the Helm chart the Service listens on port 80 and forwards to the container's `http` port 8095. |
| Edge | warehouse-infra exposes the agent through Kong at `http://localhost:8000/api/warehouse-ops-agent` (Gateway API `HTTPRoute`, rendered by the chart from `gatewayApi` in warehouse-infra's `helm-values/warehouse-ops-agent.yaml`). Kong strips the prefix (`stripPath: true`, a `URLRewrite` filter), so `/api/warehouse-ops-agent/daily-brief` reaches the router as `/daily-brief`. A second route, `warehouse-ops-agent-act`, carries `/api/warehouse-ops-agent/act` and `/api/warehouse-ops-agent/labor-reallocation` with a GET/OPTIONS-only CORS plugin (chart `httproute-act.yaml`). |
| Methods | Every REST route is `GET` except the six opt-in act-slice routes, which are `POST` (three pairs: [ADR 0027](../adr/0027-act-slice-human-confirmed-work-release.md), [ADR 0029](../adr/0029-labor-reallocation-act-slice.md) and [ADR 0035](../adr/0035-yard-and-dock-slice.md)). `/mcp` accepts every method (chi `Handle`), because Streamable HTTP uses `POST` for messages and `GET` for the event stream. |
| Authentication | None. REST and MCP are unauthenticated fleet-wide ([ADR 0006](../adr/0006-fleet-wide-auth-removal.md)). |
| CORS | `go-chi/cors`. Allowed origins come from `CORS_ALLOWED_ORIGINS` (comma-separated, default `http://localhost:5173`). Allowed methods `GET` and `OPTIONS` — deliberately *not* `POST`, so a browser fails the preflight for the act-slice routes. Behind Kong the gateway's own CORS plugin answers the preflight instead, so the chart gives `/act` a dedicated route with a `GET`/`OPTIONS`-only plugin (the rest of the agent, including `POST /mcp`, keeps the all-methods plugin). Allowed headers `Content-Type` and `Authorization`. No credentials, preflight cached for 300 s (`corsMiddleware`). |
| Middleware order | `middleware.RequestID`, `otelchi.Middleware` (one server span per request, named after the chi route pattern), `otelchimetric.NewServerRequestDuration`, `otelchimetric.NewServerActiveRequests`, `RequestLogger`, `middleware.Recoverer`, CORS. `/mcp` goes through the same chain ([ADR 0010](../adr/0010-standard-metrics-convention.md)). |
| Body | JSON with `Content-Type: application/json` (`writeJSON`). |
| Errors | An RFC 9457 `application/problem+json` document (`type`, `title`, `status`, `detail`, `instance`; `problem.go`). `detail` is caller-safe: a handler-authored sentence, or a fixed sentence plus the upstream's ADR 0018 slug; upstream free text never reaches a response body. Per-route `{"error": ...}` examples below predate that change: the status codes are still right, the body shape is the problem document. |
| Optional capabilities | A route whose use case is not wired returns `503` with an `error` message instead of panicking. Five routes depend on an optional upstream: `/master-data-gaps` (product-master), `/inbound-outlook` (inbound-receiving) and the three `/transfer-watch/*` routes (network-inventory-planning). |
| Upstream failures | Most use cases degrade instead of failing: a missing signal becomes `null`, an `unavailable` entry or a conservative `hold`. A `502` is returned only where the code says so (see each route). |

## Route index

| Method and path | Use case | Upstream calls | Statuses |
|---|---|---|---|
| `GET /healthz` | none | none | 200 |
| `GET /daily-brief` | `DailyBrief` (E3) | facility-layout, wes-work-planning, workforce-management, fulfillment-execution over MCP; warehouse-planning, slotting-optimization and order-management for the optional sections when configured | 200 |
| `GET /flow-balance/{pathId}` | `FlowBalanceAdvisory` (E1) | wes-work-planning, workforce-management, fulfillment-execution, labor-performance over MCP; Anthropic when `LLM_MODE` is not `off` | 200, 400 |
| `GET /explain-travel-factor` | `ExplainTravelFactor` | facility-layout over MCP | 200, 400, 502, 503 |
| `GET /console/orders/{id}/lifecycle` | `OrderLifecycle` (console-bff) | order-management, inventory-storage, wes-work-planning, fulfillment-execution over REST | 200, 404, 500 |
| `GET /console/reports/wms` | `ConsoleReports.ExecuteWMS` | order-management, inventory-storage and facility-layout `*-reports` readers over REST | 200, 400 |
| `GET /console/reports/wes` | `ConsoleReports.ExecuteWES` | wes-work-planning, fulfillment-execution, workforce-management and labor-performance `*-reports` readers over REST | 200, 400 |
| `GET /runtime-signals` | `RuntimeSignals` | Prometheus HTTP API, Loki `query_range` | 200 |
| `GET /master-data-gaps` | `MasterDataGaps` | product-master over MCP | 200, 400, 502, 503 |
| `GET /inbound-outlook` | `InboundOutlook` | inbound-receiving over MCP | 200, 502, 503 |
| `GET /transfer-watch/stuck` | `TransferWatch.StuckTransfers` | network-inventory-planning over MCP | 200, 400, 502, 503 |
| `GET /transfer-watch/transfers/{id}` | `TransferWatch.TransferStatus` | network-inventory-planning over MCP | 200, 400, 404, 502, 503 |
| `GET /transfer-watch/imbalance` | `TransferWatch.NetworkImbalance` | network-inventory-planning over MCP | 200, 400, 502, 503 |
| `GET /yard-dock-brief` | `YardDockBrief.Execute` | dock-scheduling and yard-management over MCP (reads only) | 200, 400, 502, 503 |
| `POST /act/release-next-work/proposals` | `ReleaseWork.Propose` | the flow-balance policy (reads only); **writes nothing** | 200, 400, 409, 413, 415, 502, 503 |
| `POST /act/release-next-work/approvals` | `ReleaseWork.Approve` | **wes-work-planning over A2A** (`release_next_work`) — the first of this agent's two writes | 200, 400, 404, 409, 410, 413, 415, 502, 503 |
| `POST /labor-reallocation/proposals` | `LaborReallocation.Propose` | workforce-management `get_staffing_gap` over MCP (reads only); **writes nothing** | 200, 400, 409, 413, 415, 502, 503 |
| `POST /labor-reallocation/proposals/{proposalId}/approvals` | `LaborReallocation.Approve` | **workforce-management over A2A** (`assign_labor`) — this agent's second write | 200, 400, 404, 409, 410, 413, 415, 502, 503 |
| `POST /labor-reallocation/proposals/{proposalId}/approve` | `LaborReallocation.Approve` | **DEPRECATED** alias of the row above ([ADR 0031](../adr/0031-approvals-route-replaces-the-approve-verb.md)): keyless, `Deprecation`/`Sunset` headers, sunset 2027-02-10 | as above, minus the key `400`/`409` |
| `POST /yard-dock/reschedule/proposals` | `AppointmentReschedule.Propose` | dock-scheduling `list_at_risk_appointments`, `get_dock_calendar`, `get_door_availability` over MCP (reads only); **writes nothing** | 200, 400, 409, 413, 415, 502, 503 |
| `POST /yard-dock/reschedule/proposals/{proposalId}/approvals` | `AppointmentReschedule.Approve` | **dock-scheduling over A2A** (`book_or_reschedule_appointment`, `operation=reschedule`) — this agent's third write | 200, 400, 404, 409, 410, 413, 415, 502, 503 |
| `/mcp` (any method) | this agent's own MCP server | see [MCP tools](../mcp/tools.md) | MCP protocol |

`Recoverer` turns a panic into a `500` on any route.

### Idempotency-Key on every POST

Every act POST above (not the deprecated alias) takes an `Idempotency-Key`
header ([ADR 0030](../adr/0030-act-slice-idempotency-key-store.md), fleet REST
guideline section 2): a client-generated value (a UUID) per logical submit,
reused on retry. A missing header is `400` `idempotency-key-required`; a value
that is not 1-128 printable ASCII characters starting and ending with a
visible character is `400` `idempotency-key-invalid`. A retry with the same key,
method, path and body gets the stored answer back, byte for byte, with
`Idempotency-Replayed: true`, and nothing runs again; the same key with
another request is `409` `idempotency-key-reused`. Which answers are kept for
24 hours is per problem type, its replay class ([ADR
0033](../adr/0033-act-problem-types-have-a-replay-class.md)): every success,
and a refusal that either depends on the request alone (`FINAL`: an invalid
body or token, an expired or already-used token) or that the act committed
before refusing (`OUTCOME`: the approvals' peer refusals after the
confirmation token was consumed). A refusal that only reflects state that can
change (`RETRYABLE`: the policy does not currently recommend, the evidence is
incomplete, the target is not understaffed, no candidate can move) is NOT
kept: the key is released and a retry — same key and body, or a new key —
executes again; a different body under a released key is a NEW request, not
`409 idempotency-key-reused`. A `5xx` is never kept, so its retry runs again
(an approval retry then answers `409 token already used`, never a second
delegation). The store is in this one process (the chart keeps
`replicaCount: 1`).

```mermaid
flowchart LR
  subgraph agent["warehouse-ops-agent router"]
    DB["GET /daily-brief"]
    FB["GET /flow-balance/:pathId"]
    TF["GET /explain-travel-factor"]
    OL["GET /console/orders/:id/lifecycle"]
    RW["GET /console/reports/wms and /wes"]
    RS["GET /runtime-signals"]
    MD["GET /master-data-gaps"]
    IO["GET /inbound-outlook"]
    TW["GET /transfer-watch/*"]
  end
  FL["facility-layout MCP"]
  WES["wes-work-planning MCP"]
  WFM["workforce-management MCP"]
  FE["fulfillment-execution MCP"]
  LP["labor-performance MCP"]
  WP["warehouse-planning MCP (optional)"]
  PM["product-master MCP (optional)"]
  IR["inbound-receiving MCP (optional)"]
  NIP["network-inventory-planning MCP (optional)"]
  OLTP["four OLTP REST APIs"]
  REP["seven *-reports REST readers"]
  PROM["Prometheus"]
  LOKI["Loki"]
  LLM["Anthropic Messages API (LLM_MODE not off)"]
  DB --> FL
  DB --> WES
  DB --> WFM
  DB --> FE
  DB --> WP
  FB --> WES
  FB --> WFM
  FB --> FE
  FB --> LP
  FB --> LLM
  TF --> FL
  OL --> OLTP
  RW --> REP
  RS --> PROM
  RS --> LOKI
  MD --> PM
  IO --> IR
  TW --> NIP
```

Source: `internal/adapters/inbound/http/router.go`, `cmd/agent/main.go`.

## Health — `GET /healthz`

No parameters. Always `200` with `{"status": "ok"}` once the server is
listening (`healthz`, router.go). It checks no upstream. The chart uses it
for both the liveness and the readiness probe. There is no `/readyz` route.

## Daily brief — `GET /daily-brief`

**Parameters:** none. The monitored paths come from
`DAILY_BRIEF_PATH_TARGETS` (see [Configuration](../operations/configuration.md)).

**Fan-out** (`usecases.DailyBrief.Execute`, sequential, per target):

| Order | Upstream tool | Arguments | Used for |
|---|---|---|---|
| once | facility-layout `list_sites` | none | site names (`siteName`); a failure leaves `siteName` empty |
| per path | wes-work-planning `get_backlog_telemetry` | `pathId` | `backlog` |
| per path | workforce-management `get_staffing_gap` | `buildingId`, `shiftId`, `pathId` | `staffing` |
| per path | fulfillment-execution `get_queue_status` | `processPath` | `queue` |
| per path | fulfillment-execution `diagnose_stuck_tasks` | `withinSeconds = 0` (already-expired leases only) | `stuck`, filtered to tasks whose type equals the path's `processPath` |
| per path, optional | warehouse-planning `get_process_path_capacity` | `pathId = planningPathId`, `location = siteCode`, window `[now, now + CAPACITY_OUTLOOK_HORIZON)`, `unitsPerOrder` and `packagesPerOrder` when set | `capacityOutlook` |
| once, optional | slotting-optimization `list_slot_plans` | `state = "Approved"`, pages of 500 (at most 10) | `slotPlanWatch` (ADR 0024) |
| per approved plan past the threshold, optional | slotting-optimization `get_slot_plan` | `plan_id` | the plan's execution counters in `slotPlanWatch.stale[]` |
| once, optional | order-management `get_promise_health` | `from` = start of today, `to` = now, no `pathId` | `promiseHealth` (ADR 0024) |
| once, optional | pick-face-replenishment `list_replenishments` | `state = "Requested"`, pages of 500 (at most 10) | `wesEdgeWatch.replenishment` (ADR 0034) |
| once per lifecycle state, optional | task-interleaving `list_hints` | `state = Active/Consumed/Expired/Superseded`, pages of 500 (at most 10) | `wesEdgeWatch.interleaving` (ADR 0034) |

**Status:** always `200`. A failed call adds an entry such as
`"wes-work-planning: <error>"` to that path's `unavailable` list and leaves
the fact out. A client whose endpoint is unset fails the same way at call
time. It does not skip the path.

**Response:**

```json
{
  "generatedAt": "2026-10-09T12:00:00Z",
  "sites": [
    {
      "siteCode": "WH1",
      "siteName": "Warehouse 1",
      "paths": [
        {
          "pathId": "pick-zone-a",
          "processPath": "PICK",
          "backlog": {"backlogDepth": 120, "wip": 8, "overAlarmThreshold": true},
          "staffing": {"plannedHeads": 6, "activeHeads": 4, "understaffed": true},
          "queue": {"depth": 40},
          "stuck": {"count": 0},
          "unavailable": ["..."],
          "exceptions": [],
          "capacityOutlook": {"...": "only when WAREHOUSE_PLANNING_MCP_ENDPOINT is set"}
        }
      ]
    }
  ],
  "openExceptions": [
    {
      "kind": "flow_balance_risk",
      "siteCode": "WH1",
      "pathId": "pick-zone-a",
      "severity": "warning",
      "summary": "2 independent flow-imbalance signal(s) correlated for path pick-zone-a",
      "evidence": ["wes-work-planning get_backlog_telemetry: over alarm threshold (backlogDepth=120, wip=8)", "..."]
    }
  ],
  "slotPlanWatch": {
    "staleAfterNs": 86400000000000,
    "stale": [
      {"planId": "plan-1", "siteId": "WH1", "approvedAt": "2026-10-15T09:00:00Z", "ageSeconds": 97200, "movesExecuted": 3, "movesTotal": 10}
    ],
    "checked": 2,
    "noApproved": false,
    "unavailable": ["only when a call failed or a plan broke the contract"]
  },
  "promiseHealth": {
    "from": "2026-10-17T00:00:00Z",
    "to": "2026-10-17T12:00:00Z",
    "promiseBasisCapability": 70,
    "promiseBasisLeadTime": 25,
    "promiseBasisNetwork": 5,
    "ordersAllocatedTotal": 100,
    "ordersSplitShipment": 10,
    "splitShipmentRate": 0.1,
    "ordersRepromised": 4,
    "repromiseRate": 0.04,
    "promiseToCutoffGapSeconds": 5400,
    "unavailable": ["only when order-management could not be read"]
  },
  "wesEdgeWatch": {
    "replenishment": {
      "total": 3,
      "open": [{"priority": "urgent", "count": 2}, {"priority": "normal", "count": 1}],
      "oldest": {"requestId": "req-1", "siteId": "WH1", "sku": "SKU-1", "priority": "urgent", "requestedAt": "2026-11-27T06:00:00Z", "ageSeconds": 108000},
      "unavailable": ["only when pick-face-replenishment could not be read"]
    },
    "interleaving": {
      "counts": [{"state": "Active", "count": 2}, {"state": "Consumed", "count": 1}, {"state": "Expired", "count": 0}, {"state": "Superseded", "count": 0}],
      "unavailable": ["only when task-interleaving could not be read"]
    }
  }
}
```

`backlog`, `staffing`, `queue`, `stuck`, `unavailable`, `exceptions` and
`capacityOutlook` are omitted when empty. The exception rule
(`policy.deriveExceptions`) counts three signals: backlog over its alarm
threshold, the path understaffed, and more than zero stuck tasks. Two
signals give a `warning` and three give a `critical`. Queue depth is
reported but is not one of the signals. `openExceptions` lists every
path's exceptions with `critical` first.

`capacityOutlook` ([ADR 0013](../adr/0013-warehouse-planning-mcp-client-and-capacity-outlook.md))
has `planningPathId`, `windowStart`, `windowEnd`, and either
`omittedReason` alone or `normalizedRate` (orders per hour),
`bottleneckStep`, `bindingConstraint`, `steps[]` (`step`, `normalizedRate`,
`bindingConstraint`) and `warnings[]`.

`slotPlanWatch` ([ADR 0024](../adr/0024-slot-plan-watch-promise-health-and-ppm-client-removal.md),
present only when `SLOTTING_OPTIMIZATION_MCP_ENDPOINT` is set) flags
Approved slot plans whose moves are not fully executed
`SLOT_PLAN_STALE_AGE` (default 24 h) after approval, oldest first, with
plan id, site, approval instant, age and `movesExecuted`/`movesTotal`. A
plan with no execution recorded reads as 0/N. `checked` counts every
Approved plan examined; `noApproved` is the explicit "no plans" state; a
non-empty `unavailable` means the section is incomplete (unreachable
slotting-optimization, a failed call, a contract-breaking plan, or the
10-page scan bound), never "all clear".

`promiseHealth` ([ADR 0024](../adr/0024-slot-plan-watch-promise-health-and-ppm-client-removal.md),
present only when `ORDER_MANAGEMENT_MCP_ENDPOINT` is set) carries
order-management's `get_promise_health` KPIs over `[from, to)` = today so
far, exactly as the tool returned them (the tool has no site dimension);
`unavailable` means unknown, not healthy.

`wesEdgeWatch` ([ADR 0034](../adr/0034-wes-edge-watch-pick-face-replenishment-and-task-interleaving.md),
present only when `PICK_FACE_REPLENISHMENT_MCP_ENDPOINT` or
`TASK_INTERLEAVING_MCP_ENDPOINT` is set) has two independently fail-open
halves. `replenishment` (pick-face-replenishment, when its endpoint is
set) counts the open (`state = "Requested"`) replenishment requests by
`priority` — a free string the upstream publishes, ordered largest count
first — with `total` and the `oldest` pending one (`requestId`, `siteId`,
`sku`, `priority`, `requestedAt`, `ageSeconds`); a request whose
`requested_at` broke the contract is dropped and named on `unavailable`.
`interleaving` (task-interleaving, when its endpoint is set) carries the
hint `counts` by lifecycle state, `Active` first; a zero count is a fact
("no active hints"), while a state whose scan failed is absent and named
on `unavailable`. The 10-page scan bound says so on `unavailable` (the
counts are then a lower bound); a non-empty `unavailable` means that half
is incomplete, never "all clear".

## Flow-balance exception — `GET /flow-balance/{pathId}`

**Parameters:** path `pathId` (wes-work-planning path id); query
`buildingId` and `shiftId`. The handler does not check that the two query
parameters are present. It passes empty strings to workforce-management,
and if that call fails the staffing signal is treated as missing.

**Fan-out** (`usecases.FlowBalanceAdvisory.Execute`):

| Upstream tool | Arguments |
|---|---|
| wes-work-planning `get_rebalance_recommendation` | `pathId` |
| workforce-management `get_staffing_gap` | `buildingId`, `shiftId`, `pathId` |
| fulfillment-execution `diagnose_stuck_tasks` | `withinSeconds = 900` (the 15-minute `defaultStuckTaskWindow`) |
| labor-performance `get_task_type_utilization` | the task type bound to `pathId` through the `processPath` of a `DAILY_BRIEF_PATH_TARGETS` entry; called only when the wes signal arrived and the path is bound |
| Anthropic Messages API | only when `LLM_MODE` is `shadow` or `on` ([ADR 0004](../adr/0004-llm-reasoner-behind-the-policy-layer.md)) |

**Response (`200`):**

| Field | Meaning |
|---|---|
| `pathId` | echoed |
| `recommendedAction` | `assign_labor`, `release_next_work` or `hold` |
| `proposedHeads` | only for `assign_labor`: planned minus active heads, at least 1 |
| `rationale` | the sentence that explains the decision |
| `partial` | `true` when a signal the decision needed was missing |
| `missingSignals` | e.g. `workforce-management.get_staffing_gap` |
| `evidence[]` | `{source, detail}` per signal that arrived, including the labor-performance reading |
| `utilization` | `{kind, rationale}` with `kind` one of `claim_flow_problem`, `starvation`, `staffing_gap_confirmed` ([ADR 0008](../adr/0008-labor-utilization-advisory-correlation.md)); omitted when there is no correlation |
| `source` | `deterministic`, `llm` or `fallback` |

**Errors:** `400` when wes-work-planning answers with a rebalance action
outside `NoActionNeeded`, `ThrottleUpstream` and `ReassignLabor`. The
message starts with `flow_balance_advisory:`. This is the only error the
use case returns. An unavailable upstream never fails the request.

## Explain travel factor — `GET /explain-travel-factor`

**Parameters:** query `fromLocationCode` and `toLocationCode` (required,
seven-segment facility-layout codes such as `WH1-STOR-AMB-A07-01-01-A`) and
`pathId` (only logged).

**Fan-out:** facility-layout `estimate_travel_distance` with the two codes.

**Response (`200`):** `metresM`, `estimated`, `kind`
(`travel_significant` when the distance is above 60 m, otherwise
`travel_negligible`) and `rationale`.

**Errors** ([ADR 0016](../adr/0016-rest-error-mapping-cors-and-strict-path-target-config.md),
[ADR 0018](../adr/0018-mcp-tool-error-slug-classification.md)):

| Status | When |
|---|---|
| `400` | a location code is missing, or facility-layout rejects the call with a validation slug (`malformed-*`, `invalid-*`, `*-required`, `validation-failed`, `missing-location-code`) |
| `502` | facility-layout is unreachable or rejects the call with any other slug, or with text that has no slug |
| `503` | `FACILITY_LAYOUT_MCP_ENDPOINT` is unset, so no facility-layout client and no use case is wired (`{"error":"explain travel factor not configured"}`, [ADR 0023](../adr/0023-skip-mcp-clients-without-an-endpoint.md)) |

## Order lifecycle — `GET /console/orders/{id}/lifecycle`

The console-bff view behind warehouse-console's Order Lifecycle screen
([ADR 0002](../adr/0002-micro-frontend-console-architecture.md)).

**Parameters:** path `id`, the order id.

**Fan-out** (`usecases.OrderLifecycle.Execute`, sequential, 5 s HTTP
timeout per call, `internal/adapters/outbound/restclient/clients.go`):

| Order | Request | Base URL variable |
|---|---|---|
| 1 | `GET /orders/<id>` | `ORDER_MANAGEMENT_REST_URL` |
| 2 | `GET /reservations?demandRef=<id>` | `INVENTORY_STORAGE_REST_URL` |
| 3 | `GET /work-units?reference=<id>` | `WES_WORK_PLANNING_REST_URL` |
| 4 | `GET /tasks?orderRef=<workUnitId>` once per work unit from step 3 | `FULFILLMENT_EXECUTION_REST_URL` |

Steps 2-4 are paged collections: each request sends `limit=500`, reads the
`items` array of the `{items, nextCursor}` envelope and follows `nextCursor`
(filters repeated) until it is absent. More than 20 pages for one call is
an error, never a silent truncation.

**Response (`200`):** `orderId` plus four stages. A stage is `null` when
its context did not answer:

- `orderManagement`: `status`, `allowPartialShipment`, `promiseDate`,
  `lines[]` (`lineNo`, `sku`, `quantity`, `status`) and `receivedAt`.
- `inventory`: `reservations[]` (`sku`, `quantity`, `status`).
- `planning`: `workUnits[]` (`workUnitId`, `pathId`, `status`, `fragile`,
  `giftWrap`).
- `fulfillment`: `tasks[]` (`taskId`, `taskType`, `status`, `stationId`,
  `weightDiscrepancy`, `leaseExpiredCount`), `packageSealed` and
  `labelApplied`.

Some fields are fixed by the mapper in `toOrderLifecycleDTO`:
`receivedAt` is always `null`, `fragile` is always `false`,
`weightDiscrepancy` is always `false` and `leaseExpiredCount` is always
`0`. `packageSealed` and `labelApplied` are both `true` exactly when a
`SLAM` task has status `COMPLETED`.

**Errors:** `404 {"error": "order not found"}` when order-management
answers 404. Any other order-management failure leaves `orderManagement`
`null` in a `200`. `500 {"error": "internal error"}` is defensive only: the
use case returns no other error today.

## WMS and WES dashboards — `GET /console/reports/wms`, `GET /console/reports/wes`

The console-bff dashboards ([ADR 0003](../adr/0003-console-bff-report-dashboards.md)).

**Parameters:** query `from` and `to`, both optional RFC3339 timestamps.
With neither, the window is the last 24 hours. With only `to`, `from` is
24 hours before it. With only `from`, `to` is now.

**Fan-out:** every section runs concurrently (`ConsoleReports.runSections`)
with a 5 s HTTP timeout. Each section makes two calls to that context's
`*-reports` reader: `GET <path>?from=<UTC RFC3339>&to=<UTC RFC3339>` and
`GET <path>/freshness`, which answers `{"lagSeconds": <float>}`.

| Dashboard | Section `id` | `title` | `chartKind` | Reader path | Base URL variable | Series |
|---|---|---|---|---|---|---|
| wms | `order-funnel` | Order Funnel | `funnel` | `/reports/funnel` | `ORDER_MANAGEMENT_REPORTS_REST_URL` | Received, Allocated (includes partial allocations), Released, Cancelled / Failed |
| wms | `inventory-flow-accuracy` | Inventory Flow Accuracy | `bar` | `/reports/flow-accuracy` | `INVENTORY_STORAGE_REPORTS_REST_URL` | Stowed, Picked, Discrepancies, Unlocated |
| wms | `catalog-growth` | Catalog Growth | `line` | `/reports/catalog-growth` | `FACILITY_LAYOUT_REPORTS_REST_URL` | slots registered per `dayBucket` |
| wes | `planning-throughput` | Planning Throughput | `line` | `/reports/throughput` | `WES_WORK_PLANNING_REPORTS_REST_URL` | work units completed per `hourBucket` |
| wes | `fulfillment-throughput` | Fulfillment Throughput | `bar` | `/reports/throughput` | `FULFILLMENT_EXECUTION_REPORTS_REST_URL` | completions per task type, sorted by name |
| wes | `labor-management` | Workforce Labor | `bar` | `/reports/labor` | `WORKFORCE_MANAGEMENT_REPORTS_REST_URL` | Shifts Started, Labor Assigned, Understaffing Events |
| wes | `labor-performance` | Labor Performance (Efficiency %) | `bar` | `/reports/performance` | `LABOR_PERFORMANCE_REPORTS_REST_URL` | mean efficiency per task type; a task type whose mean is `null` is left out |

**Response (`200`):**

```json
{
  "from": "2026-10-08T12:00:00Z",
  "to": "2026-10-09T12:00:00Z",
  "generatedAt": "2026-10-09T12:00:00Z",
  "sections": [
    {
      "id": "order-funnel",
      "title": "Order Funnel",
      "sourceContext": "order-management",
      "chartKind": "funnel",
      "available": true,
      "error": null,
      "freshnessLagSeconds": 4.2,
      "series": [{"label": "Received", "value": 12}]
    }
  ]
}
```

A section whose reader fails has `available: false`,
`error: "<context> reports not available"` and `series: []`. A failed
freshness call leaves `freshnessLagSeconds` `null` and keeps the section
available.

**Errors:** `400` when `from` or `to` is not RFC3339, or when `to` is not
after `from`.

## Runtime signals — `GET /runtime-signals`

**Parameters:** none. The services and the namespace come from
`RUNTIME_SIGNALS_SERVICES` and `RUNTIME_SIGNALS_NAMESPACE`. The window is
fixed at 10 minutes (`newRuntimeSignals`, `cmd/agent/main.go`).

**Fan-out** (`usecases.RuntimeSignals.Execute`):

| Source | Query |
|---|---|
| Loki, once | `GET /loki/api/v1/query_range` with `{namespace="<namespace>"} \|~ "(?i)error\|fatal"` over 600 s, at most 50 lines. Each line is counted for the service in its `app` label, or else its `container` label. |
| Prometheus, per service | `sum(increase(istio_requests_total{destination_service_name="<svc>"}[10m]))`, the same with `response_code=~"5.."`, and `histogram_quantile(0.99, sum by (le) (rate(istio_request_duration_milliseconds_bucket{destination_service_name="<svc>"}[10m])))`, all through `GET /api/v1/query` |

**Response (`200`, always):**

```json
{
  "generatedAt": "2026-10-09T12:00:00Z",
  "services": [
    {
      "serviceName": "order-management",
      "severity": "warning",
      "errorRate": 0.012,
      "errorRateSeverity": "warning",
      "latencyP99Ms": 240,
      "latencyP99Severity": "normal",
      "recentErrorLogs": 3,
      "sampleWindowMins": 10
    }
  ],
  "unavailableSources": ["loki"]
}
```

Severities are `normal`, `warning` or `critical`. The error rate is
`warning` from 1% and `critical` from 5%. The p99 latency is `warning` from
1000 ms and `critical` from 3000 ms. `severity` is the worse of the two,
raised to at least `warning` when `recentErrorLogs` is above 0.
`unavailableSources` lists `loki` when `LOKI_URL` is unset or the query
failed, and `prometheus` when any Prometheus query failed. With
`PROMETHEUS_URL` unset the agent uses a stub reader that returns no
samples, so every metric reads 0 (`normal`) and `prometheus` is not listed.

## Master-data gaps — `GET /master-data-gaps`

[ADR 0020](../adr/0020-product-master-mcp-client-and-master-data-gaps.md).

**Parameters:** query `kind` (optional, `unclassified` or
`dimension-discrepancy`) and `cursor` (optional, the `nextCursor` of an
earlier incomplete scan).

**Fan-out:** product-master `list_products`, 500 products per page, at
most 10 pages (5,000 products) per request. With `kind=unclassified` the
call asks product-master for unclassified products only
(`classified=false`).

**Response (`200`):** `scanned`, `complete`, `nextCursor` (only when
`complete` is `false`), `unclassifiedCount`, `dimensionDiscrepancyCount`
and `gaps[]`. Each gap has `sku`, `description`, `version`, `kinds[]`,
`rationale[]`, and for a dimension discrepancy `declared` and `measured`
(`lengthMm`, `widthMm`, `heightMm`, `weightG`, `volumeMm3`), `measuredAt`
and `deviceId`.

| Status | When |
|---|---|
| `400` | unknown `kind`, or product-master rejects the cursor with a validation slug |
| `502` | product-master is unreachable or a page fails. The report has no partial mode. |
| `503` | `PRODUCT_MASTER_MCP_ENDPOINT` is unset (`{"error": "product-master not configured"}`) |

## Inbound outlook — `GET /inbound-outlook`

[ADR 0021](../adr/0021-inbound-receiving-mcp-client-and-inbound-outlook.md).

**Parameters:** none.

**Fan-out:** inbound-receiving `list_asns` (state `Registered`),
`list_appointments` (from now to now + 24 h), `list_receipts` (state
`Open`, only when `INBOUND_STALE_RECEIPT_AGE` is set) and `list_receipts`
(state `Closed`). Each scan reads at most 10 pages of 500.

**Response (`200`):** `generatedAt`, `appointmentsUntil`, `dayFrom` and
`dayTo` (today in the agent's local time zone), `staleAfterSeconds` (omitted
when the stale age is unset) and four sections: `awaitingAsns`,
`upcomingAppointments`, `staleReceipts` and `discrepantReceipts`. Each
section is `{omitted, complete, count, items[]}`. `omitted` is present
only when the section could not be built, so an omitted section means
"unknown", not "nothing to report". `complete: false` means the
5,000-record bound was reached.

| Section | Item fields |
|---|---|
| `awaitingAsns` | `asnNumber`, `supplierRef`, `expectedArrival`, `state`, `overdue` |
| `upcomingAppointments` | `appointmentId`, `doorCode`, `carrier`, `windowStart`, `windowEnd`, `asnNumbers[]`, `state` (`Booked` or `CheckedIn`) |
| `staleReceipts` | `receiptId`, `asnNumber`, `doorCode`, `openedAt`, `openForSeconds` |
| `discrepantReceipts` | `receiptId`, `asnNumber`, `doorCode`, `openedAt`, `closedAt`, `discrepancies[]` (`lineNo`, `sku`, `kind`, `expectedQty`, `receivedQty`, `damagedQty`) |

| Status | When |
|---|---|
| `502` | every section that was attempted failed |
| `503` | `INBOUND_RECEIVING_MCP_ENDPOINT` is unset (`{"error": "inbound-receiving not configured"}`) |

## Transfer watch — `GET /transfer-watch/*`

[ADR 0019](../adr/0019-network-inventory-planning-transfer-watch.md). All
three routes answer `503` with
`{"error": "transfer watch not configured (network-inventory-planning endpoint unset)"}`
while `NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT` is unset.

### `GET /transfer-watch/stuck`

**Parameters:** query `olderThanMinutes` (required, a positive integer),
`state` (optional, one of the non-terminal states `DRAFT`, `PROPOSED`,
`APPROVED`, `ALLOCATING`, `ALLOCATED`, `PICKED`, `IN_TRANSIT`, `ARRIVED`)
and `limit` (optional, 0 to 200; 0 or absent uses the upstream default).

**Fan-out:** network-inventory-planning `find_stuck_transfers`.

**Response (`200`):** `total` (every match before paging), `transfers[]`
and `causeCount[]` (`cause`, `count`, highest count first). Each transfer
has `id`, `state`, `sku`, `quantity`, `pickedQuantity`, `originSiteId`,
`destinationSiteId`, `reservationId`, `rejectionReason`, `createdAt`,
`updatedAt` and `triage` (`cause`, `summary`, `nextCheck`).

The triage cause comes from the state alone (`policy.TriageTransfer`):
`ALLOCATING` is `inventory-reply-missing`, `ALLOCATED` and `PICKED` are
`floor-work-not-progressing`, `IN_TRANSIT` and `ARRIVED` are
`destination-receipt-missing`, a finished transfer is `none`, and any
other state is `unclassified`.

**Errors:** `400` when `olderThanMinutes` or `limit` is not an integer,
`olderThanMinutes` is not positive, `limit` is outside 0–200, `state` is
unknown or terminal, or the upstream rejects the input with a validation
slug. `502` for any other upstream failure.

### `GET /transfer-watch/transfers/{id}`

**Parameters:** path `id`, the transfer id.

**Fan-out:** network-inventory-planning `get_transfer`.

**Response (`200`):** the transfer fields above, plus `audit[]` (`seq`,
`from`, `to`, `event`, `cause`, `occurredAt`) and `triage`.

**Errors:** `404` when the upstream answers with a `*-not-found` slug,
`400` for a validation slug, `502` otherwise.

### `GET /transfer-watch/imbalance`

**Parameters:** none.

**Fan-out:** network-inventory-planning `simulate_transfer_options`.

**Response (`200`):** `advisory`, `asOf`, `imbalanced`, `summary`,
`nextCheck` and `sites[]` (`site`, `balance` (`short` or `covered`),
`originEnabled`, `destinationEnabled`, `totalDemand`,
`capacityOverWindow`, `capacityHeadroom`, `explanation`).

**Errors:** `502` when the simulation fails. Network-inventory-planning
answers with a tool error until its read models are fresh, and the agent
passes that through instead of returning an empty reading. `400` for a
validation slug.

## Act slice — `POST /act/release-next-work/*`

The only write this agent performs ([ADR 0027](../adr/0027-act-slice-human-confirmed-work-release.md)),
and only after an explicit two-call human confirmation. **Opt-in:** both routes
answer `503` until `WES_WORK_PLANNING_A2A_URL` is set. REST only — there is no
MCP tool for either, by design. Both require an `Idempotency-Key` (see
above), `Content-Type: application/json` (anything else is `415`), an 8 KiB
body at most (`413`), and reject unknown fields and trailing data (`400`).

### `POST /act/release-next-work/proposals`

Body `{"pathId": "...", "buildingId": "...", "shiftId": "..."}` (all three
required, same meaning as `GET /flow-balance/{pathId}`). Runs the flow-balance
policy and returns `200` with a confirmation token **only** if the policy
itself recommends `release_next_work` on complete evidence:

```json
{
  "token": "<opaque, single-use>",
  "expiresAt": "2026-10-29T12:05:00Z",
  "action": "release_next_work",
  "pathId": "pick-zone-a",
  "source": "deterministic",
  "recommendation": { "...": "the full /flow-balance body: action, rationale, evidence, ..." },
  "exceptionContext": { "status": "ok", "summary": { "openCount": 17, "cases": [
    { "caseId": "case-90a1a2e0", "status": "OPEN", "queue": "problem-solve",
      "severity": "HIGH", "escalated": true, "reason": "CartonDiscrepancyRaised" } ] } }
}
```

`exceptionContext` is **advisory** ([ADR 0028](../adr/0028-advisory-exception-context-on-release-proposals.md)):
what is open at exception-management that a human should know before
approving, asked over A2A and read-only. It never decides whether a token is
minted. `status` is `ok` (`summary.openCount` is the number of `OPEN`
cases, nobody has triaged or assigned them yet; `cases` is the worst
few, at most 10, escalated first then newest opened first, and `[]` when none),
`unavailable` (the peer failed, answered off-contract or took over 3 s; no
`summary`) or `disabled` (`EXCEPTION_MANAGEMENT_A2A_URL` unset; no `summary`).
It is warehouse-wide: exception cases carry no process-path id. Refusals
(`400`/`409`/`502`) never carry it and never call the hub.

`409` when the policy recommends anything else (the message names the current
recommendation) or the recommendation rests on partial signals. `400` on
missing parameters. `502` if an upstream read failed.

### `POST /act/release-next-work/approvals`

Body `{"token": "..."}`. Verifies the token, consumes it (**at most once**),
and delegates the release to the wes-work-planning agent:

```json
{ "pathId": "pick-zone-a", "workUnitId": "wu-...", "cpt": "2026-12-24T09:00:00Z",
  "reference": "...", "executedAt": "2026-10-29T12:00:03Z" }
```

| Status | Meaning |
|---|---|
| `400` | token missing, malformed, forged, or for a non-act-enabled action |
| `404` | wes-work-planning does not know the path |
| `409` | token already used; or planning has nothing pending to release (a legitimate outcome) |
| `410` | token expired (`APPROVAL_TTL`, default 5 min) — propose again |
| `502` | the planning agent is unreachable or answered off-contract. The release outcome is unknown and the token is spent: check planning, then propose again |

The release itself is a delegation, not a data write: planning keeps every
release decision, and the authoritative fact still comes back as the
`WorkReleased` CloudEvent on Kafka.

**Verified behaviour of the `404` (code, not spec).** `404` is real. The
router maps `ports.ErrUnknownWorkPlanningPath` to `404` in `writeActErrorFor`
(`internal/adapters/inbound/http/act_release_work.go`); the A2A client raises it
when wes-work-planning answers an in-band problem with status 404
(`mapProblem` in `internal/adapters/outbound/a2a/client.go`), and the router
test `TestApproveStatusMapping` pins `unknown path is 404`
(`act_release_work_test.go`). It is the only `404` this route returns: a
missing, forged or unknown token is `400`, and an unwired act slice is `503`. **Spec gap:** `apis/openapi.yaml` declares
`400, 409, 410, 413, 415, 502, 503` for `postReleaseApproval` but no `404`, while the sibling `POST /labor-reallocation/proposals/{proposalId}/approvals`
declares it. The spec lags the code here; it is out of scope for a docs change,
so it is reported rather than edited.

## Labor reallocation — `POST /labor-reallocation/*`

The second and last write this agent performs ([ADR 0029](../adr/0029-labor-reallocation-act-slice.md)),
again only after an explicit two-call human confirmation. **Opt-in:** both
routes answer `503` until `WORKFORCE_MANAGEMENT_A2A_URL` is set (and
`WORKFORCE_MANAGEMENT_MCP_ENDPOINT`, for the staffing reads). REST only — the
read side is the separate, token-less MCP tool `labor_reallocation_outlook`.
Both routes share the act-slice transport rules: an `Idempotency-Key`,
`Content-Type: application/json` (else `415`), an 8 KiB body at most (`413`),
unknown fields and trailing data rejected (`400`), GET/OPTIONS-only CORS.

### `POST /labor-reallocation/proposals`

Body `{"siteCode": "WH1", "shiftId": "S1", "toPathId": "pack", "candidates":
[{"associateId": "a1", "fromPathId": "pick"}]}`. `siteCode`, `shiftId`,
`toPathId` and one to twenty `candidates` are required (`fromPathId` is
optional: omit it when the associate's current path is unknown). An optional
`scheduledShiftId` (the id workforce-scheduling minted for the shift,
[ADR 0041](../adr/0041-scheduled-shift-id-next-to-the-legacy-shift-id.md)) may
sit next to `shiftId`: it is echoed in the answer right after `shiftId`, only
when sent (an empty string or `null` counts as omitted in the answer), and it is
never sent to workforce-management, which keeps reading the plan by `shiftId`. The
`Idempotency-Key` fingerprint is byte-level, so under one key the omitted member,
`""` and `null` are three different requests (`409 idempotency-key-reused`). The
name is camelCase only: `scheduled_shift_id` is a `400` (unknown field). The candidates
are caller-supplied because workforce-management publishes no associate list.
Reads `get_staffing_gap` for the target and each distinct origin path and
returns `200` only if the target is understaffed and at least one candidate can
move:

```json
{
  "siteCode": "WH1", "shiftId": "S1", "scheduledShiftId": "0194f3c2-7b1a-7c3e-8a5d-1234567890ab",
  "target": { "pathId": "pack", "plannedHeads": 10, "activeHeads": 7, "understaffed": true },
  "proposals": [{
    "proposalId": "lrp-6f1c...", "rank": 1, "token": "<opaque, single-use, bound to this move>",
    "expiresAt": "2026-11-02T12:05:00Z",
    "associateId": "a1", "fromPathId": "pick", "toPathId": "pack",
    "reasonCodes": ["target_path_understaffed", "origin_path_above_plan"],
    "evidence": [{ "tool": "workforce-management get_staffing_gap", "summary": "path pack: plannedHeads=10 activeHeads=7 understaffed=true" },
                 { "tool": "workforce-management get_staffing_gap", "summary": "path pick: plannedHeads=5 activeHeads=8 understaffed=false" }],
    "nextCheck": "Read-only: call workforce-management get_staffing_gap (siteCode=WH1, shiftId=S1) for pathId=pack and confirm it is still understaffed, and for pathId=pick and confirm it is still above its plannedHeads"
  }],
  "skipped": [{ "associateId": "a2", "reason": "already_on_target_path" }]
}
```

(`scheduledShiftId` appears in the example only because the request sent one;
a request without it gets the same body without that member.)

At most three proposals, ranked; never more than the path is short of
`plannedHeads`. `reasonCodes`: `target_path_understaffed`,
`origin_path_above_plan`, `no_current_path_stated`. `skipped[].reason`:
`duplicate_associate`, `already_on_target_path`, `origin_status_unavailable`,
`origin_path_understaffed`, `origin_path_not_above_plan`,
`origin_surplus_already_used`, `move_limit_reached`. Refusals never carry a
token: `400` invalid input (blank or over-long ids, a malformed
`scheduledShiftId`, no or more than 20 candidates); `409` the target is not understaffed, or no offered associate can
move; `502` the target reading failed (an unknown path surfaces here).

### `POST /labor-reallocation/proposals/{proposalId}/approvals`

Body `{"token": "...", "approvedBy": "supervisor-1"}`. `approvedBy` is required
(non-blank, no control characters, at most 128 characters). Verifies the token,
checks it belongs to the `proposalId` in the path, consumes it (**at most
once**) and delegates ONE move to workforce-management's `assign_labor` skill
with `{associateId, pathId, proposalId, approvedBy, agentId:
"warehouse-ops-agent"}`:

```json
{ "proposalId": "lrp-6f1c...", "associateId": "a1", "pathId": "pack",
  "assignmentId": "a1@pack", "approvedBy": "supervisor-1", "executedAt": "2026-11-02T12:00:03Z" }
```

| Status | Meaning |
|---|---|
| `400` | token missing, malformed, forged or of another kind; the token belongs to another proposal; `approvedBy` missing or invalid; or workforce-management refused the arguments |
| `404` | workforce-management does not know the associate or the path |
| `409` | token already used; or workforce-management refused on a domain rule (certification, break, shift ended, ...) |
| `410` | token expired (`APPROVAL_TTL`, default 5 min) — propose again |
| `502` | the workforce-management agent is unreachable or answered off-contract. The outcome is unknown and the token is spent: check workforce-management, then propose again |

Nothing is persisted here. The authoritative fact is the `LaborAssigned`
CloudEvent workforce-management publishes, carrying `initiated_by`
(`via: "a2a"`, `proposal_id`, `approved_by`, `agent_id`).

### `POST /labor-reallocation/proposals/{proposalId}/approve` (deprecated)

The verb route this one replaced ([ADR 0031](../adr/0031-approvals-route-replaces-the-approve-verb.md)).
It still answers exactly as before (same body, same statuses, no
`Idempotency-Key`), and every answer, errors included, carries:

```http
Deprecation: @1794268800
Sunset: Wed, 10 Feb 2027 00:00:00 GMT
Link: <approvals>; rel="successor-version"
```

It may stop answering after the Sunset date. It is not in `apis/openapi.yaml`.
Move to `.../approvals` and send an `Idempotency-Key`.


## Yard and dock — `GET /yard-dock-brief` and `POST /yard-dock/reschedule/*`

The yard-and-dock slice ([ADR 0035](../adr/0035-yard-and-dock-slice.md)).
`GET /yard-dock-brief?siteId=WH1` is the read side; the two `POST` routes are
the third and last write this agent performs, again only after an explicit
two-call human confirmation. REST only for the write: the read side of the
proposal is the separate, token-less MCP tool `propose_reschedule_appointment`.

### `GET /yard-dock-brief?siteId=`

The brief of one site: `atRiskAppointments` (dock-scheduling
`list_at_risk_appointments`, with the door and the trailers of the yard board
involved), `dwellOutliers` (yard-management `get_yard_dwell_report` rows and
the board's trailers past the site's own `get_yard_policy` dwell threshold for
their kind; a kind with no declared threshold is never judged) and
`blockedMoves` (open `list_moves` of trailers the board shows on hold). Ranking
is deterministic and ends on the id; every item carries `sources` (the tool
and the ids it came from). Each section is `{omitted?, complete, ...items}`:
`omitted` says why a section could not be produced and is NOT "nothing to
report"; `complete=false` means the per-request page bound (5 pages of 100) was
reached. `400` no or invalid `siteId`; `502` every read failed; `503` neither
`DOCK_SCHEDULING_MCP_ENDPOINT` nor `YARD_MANAGEMENT_MCP_ENDPOINT` is set.

### `POST /yard-dock/reschedule/proposals`

Body `{"siteId": "WH1", "appointmentId": "appt-..."}`; `appointmentId` is
optional (omit it to take the top-ranked at-risk appointment that has a valid
slot). **Opt-in:** `503` until `DOCK_SCHEDULING_A2A_URL` is set (and
`DOCK_SCHEDULING_MCP_ENDPOINT`, for the dock reads). Writes nothing: it answers
the chosen `appointment` (id, door, window, `version`, cause), the
`proposedSlot` on the SAME door (the earliest slot of the appointment's own
length, not before now, its original start or the carrier's ETA, on the site's
slot grid, inside the door's free windows), `reasonCodes`, the verbatim
readings it rests on, the next read-only check, the appointments passed over
with the reason, and a `proposalId` (`ydp-...`), `token` and `expiresAt`. The
token binds the appointment, the door, the window AND the version read. `409`
nothing at risk, the named appointment is not at risk, or no at-risk
appointment has a free slot; `400` bad input; `502` a dock read failed.

### `POST /yard-dock/reschedule/proposals/{proposalId}/approvals`

Body `{"token": "...", "approvedBy": "planner-1"}`. Verifies the token, checks it
belongs to the `proposalId` in the path, consumes it (**at most once**) and
delegates ONE reschedule to dock-scheduling's `book_or_reschedule_appointment`
skill with `{operation: "reschedule", appointmentId, doorCode, windowStart,
windowEnd, expectedVersion, idempotencyKey, proposalId, approvedBy, agentId:
"warehouse-ops-agent"}`; the idempotency key is derived from the proposal id.

| Status | Meaning |
|---|---|
| `400` | token missing, malformed, forged or of another kind; the token belongs to another proposal; `approvedBy` missing or invalid; or dock-scheduling refused the arguments |
| `404` | dock-scheduling does not know the appointment or the door |
| `409` | token already used; the appointment changed since it was proposed (the `expectedVersion` guard); or dock-scheduling refused on a domain rule |
| `410` | token expired (`APPROVAL_TTL`, default 5 min) — propose again |
| `502` | the dock-scheduling agent is unreachable or answered off-contract. The outcome is unknown and the token is spent: check dock-scheduling, then propose again |

Nothing is persisted here. dock-scheduling stamps the change as agent-initiated
on its side; this agent's audit trail is its log line, the A2A span and the
`proposalId` / `approvedBy` it passes.

## MCP endpoint — `/mcp`

`r.Handle("/mcp", ...)` mounts this agent's own MCP server on the same
router (router.go line 134). It uses Streamable HTTP in stateless mode
(`mcp.StreamableHTTPOptions{Stateless: true}`, `server.go`,
[ADR 0012](../adr/0012-horizontal-autoscaling-single-deployment.md)), so
any replica can answer any request. The route is registered only when the
composition root passes an MCP handler, which `cmd/agent` always does. The
tools are listed on [MCP tools](../mcp/tools.md).

## First calls

```bash
BASE=http://localhost:8095                      # or http://localhost:8000/api/warehouse-ops-agent through Kong
curl -s $BASE/healthz
curl -s $BASE/daily-brief | jq '.openExceptions'
curl -s "$BASE/flow-balance/pick-zone-a?buildingId=wh1&shiftId=shift-1" | jq .
curl -s "$BASE/console/reports/wes?from=2026-10-09T00:00:00Z" | jq '.sections[] | {id, available}'
curl -s "$BASE/transfer-watch/stuck?olderThanMinutes=30&limit=20" | jq .
```
