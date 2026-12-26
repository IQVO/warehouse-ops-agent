---
id: tools
title: MCP tools
sidebar_label: MCP tools
description: Every tool on warehouse-ops-agent's own MCP server, with its input fields, read-only annotation, registration condition and the upstream calls behind it.
---

# MCP tools

warehouse-ops-agent runs its own MCP server so an agentic host can read
its recommendations the same way it reads a bounded context's facts. The
server is mounted at `/mcp` on the same router and port as the REST routes
(`AGENT_ADDR`, default `:8095`). It uses Streamable HTTP in stateless mode
(`internal/adapters/inbound/mcp/server.go`) and needs no authentication
([ADR 0006](../adr/0006-fleet-wide-auth-removal.md)). There is no separate
`cmd/mcp` binary.

The server identifies itself as `warehouse-ops-agent-mcp` version `1.0.0`.
Every tool call runs inside an OTel span named `mcp.tool <name>` with the
attribute `mcp.tool.name` (`addTool` in `tools.go`).

## Authority levels

Every tool declares exactly one authority level in its `_meta` under
`com.warehouse/authority` (fleet contract G1-G3): the thirteen plain reads are
`L1`, `labor_reallocation_outlook` and `propose_reschedule_appointment` are `L2`
because each recommends a concrete action a human may then approve over REST.
There is no `L3`/`L4` tool on this server: the agent's three writes are
REST-only act slices. The levels live in
`internal/adapters/inbound/mcp/authority.go`; a tool missing from that table
panics at registration, and `TestEveryToolDeclaresExactlyOneAuthorityLevel`
registers every tool and pins the table to the registered set. Each tool call's
`mcp.tool <name>` span also carries `gen_ai.operation.name=execute_tool`,
`gen_ai.agent.name=warehouse-ops-agent` and `warehouse.authority`.

## Tool list

The table below comes from a live `tools/list` call against a binary built
from this branch, with the three optional upstreams configured. "Required"
is the `required` array of the published input schema: the go-sdk marks
every field without `omitempty` as required.

| Tool | Read-only | Registered when | Required inputs | Optional inputs | Same answer as |
|---|---|---|---|---|---|
| `get_daily_brief` | yes | always | none | none | `GET /daily-brief` (without `generatedAt`) |
| `list_open_exceptions` | yes | always | none | `severity` | the `openExceptions` of `GET /daily-brief` |
| `get_flow_balance_exception` | yes | always (the use case is always wired) | `buildingId`, `shiftId`, `pathId` | none | `GET /flow-balance/{pathId}` |
| `explain_travel_factor` | yes | `FACILITY_LAYOUT_MCP_ENDPOINT` set ([ADR 0023](../adr/0023-skip-mcp-clients-without-an-endpoint.md)) | `pathId`, `fromLocationCode`, `toLocationCode` | none | `GET /explain-travel-factor` |
| `detect_stranded_reservation` | yes | always | `taskType`, `sku`, `minUsableThreshold` | `withinSeconds`, `reservationId`, `binId` | no REST route |
| `find_master_data_gaps` | yes | `PRODUCT_MASTER_MCP_ENDPOINT` is set | none | `kind`, `cursor` | `GET /master-data-gaps` |
| `get_inbound_outlook` | yes | `INBOUND_RECEIVING_MCP_ENDPOINT` is set | none | none | `GET /inbound-outlook` |
| `triage_stuck_transfers` | yes | `NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT` is set | `olderThanMinutes` | `state`, `limit` | `GET /transfer-watch/stuck` |
| `get_transfer_status` | yes | `NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT` is set | `transferId` | none | `GET /transfer-watch/transfers/{id}` |
| `explain_network_imbalance` | yes | `NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT` is set | none | none | `GET /transfer-watch/imbalance` |
| `get_network_order_outlook` | yes | `CUSTOMER_ORDERING_MCP_ENDPOINT` is set ([ADR 0026](../adr/0026-network-outlook-and-process-path-client.md)) | `orderId` | none | no REST route |
| `get_network_node_outlook` | yes | `NODE_TOPOLOGY_MCP_ENDPOINT` is set ([ADR 0026](../adr/0026-network-outlook-and-process-path-client.md)) | `nodeId` | none | no REST route |
| `labor_reallocation_outlook` | yes | `WORKFORCE_MANAGEMENT_MCP_ENDPOINT` is set ([ADR 0029](../adr/0029-labor-reallocation-act-slice.md)) | `siteCode`, `shiftId`, `toPathId`, `candidates` (1-20 of `associateId`, optional `fromPathId`) | `scheduledShiftId` ([ADR 0041](../adr/0041-scheduled-shift-id-next-to-the-legacy-shift-id.md): a plain optional string, so omit it or send an empty string; a JSON `null` and the snake_case spelling are tool errors; echoed in the answer, never sent to workforce-management) | the ranking behind `POST /labor-reallocation/proposals`, **without** a token, proposal id or expiry |
| `get_yard_dock_brief` | yes | `DOCK_SCHEDULING_MCP_ENDPOINT` or `YARD_MANAGEMENT_MCP_ENDPOINT` is set ([ADR 0035](../adr/0035-yard-and-dock-slice.md)) | `siteId` | none | `GET /yard-dock-brief` |
| `propose_reschedule_appointment` | yes | `DOCK_SCHEDULING_MCP_ENDPOINT` is set ([ADR 0035](../adr/0035-yard-and-dock-slice.md)) | `siteId` | `appointmentId` | the proposal of `POST /yard-dock/reschedule/proposals`, with no token, proposal id or expiry |

All fifteen carry `ReadOnlyHint: true`. The agent has no write tool.

The count is verified against the registration code: `registerTools` in
`internal/adapters/inbound/mcp/tools.go` adds ten (`get_daily_brief`,
`list_open_exceptions`, `get_flow_balance_exception`, `explain_travel_factor`,
`detect_stranded_reservation`, `find_master_data_gaps`, `get_inbound_outlook`,
`get_network_order_outlook`, `get_network_node_outlook` and, through
`registerLaborReallocationTool`, `labor_reallocation_outlook`),
`registerYardDockTools` in the same file adds two (`get_yard_dock_brief`,
`propose_reschedule_appointment`, ADR 0035),
`registerTransferWatchTools` in `transfer_watch.go` adds three
(`triage_stuck_transfers`, `get_transfer_status`, `explain_network_imbalance`),
and the `toolAuthority` table in `authority.go` has exactly those fifteen
entries (thirteen `L1`, two `L2`). This server has no registry golden file of its
own: the `testdata/*_tools.golden.json` files under
`internal/adapters/outbound/mcpclient` pin the *upstream* servers' registries,
not this one.
`internal/architecture/zerowrite/zerowrite_test.go`
(`TestNoMutatingToolAnnotationInMCPServer`) fails the build if a tool is
registered without the read-only hint. See the
[governance note](./governance-note.md) for why.

`explain_travel_factor` requires `pathId` in its schema although the use
case only logs it. A host must send it, and an empty string is accepted.

## Inputs and behaviour

### `get_daily_brief`

No input. Returns `sites` and `openExceptions` with the same shape as
[`GET /daily-brief`](../api/http-routes.md). It never fails: an unavailable
upstream shows up in a path's `unavailable` list.

### `list_open_exceptions`

| Field | Type | Meaning |
|---|---|---|
| `severity` | string, optional | Minimum severity: `info`, `warning` or `critical`. Omit it to get every exception. |

Returns `count` and `exceptions[]`. Any other `severity` value is a tool
error, `invalid severity "<value>": must be info, warning, or critical`
(`errors.go`). It is never replaced by a default.

### `get_flow_balance_exception`

| Field | Type | Meaning |
|---|---|---|
| `buildingId` | string | building of the path, for the workforce-management staffing lookup |
| `shiftId` | string | shift to check staffing against |
| `pathId` | string | wes-work-planning path id |

Returns `pathId`, `recommendedAction` (`assign_labor`, `release_next_work`
or `hold`), `proposedHeads`, `rationale`, `partial`, `missingSignals`,
`evidence[]` (`source`, `detail`), `utilization` and `source`
(`deterministic`, `llm` or `fallback`). It fails only when
wes-work-planning returns an unknown rebalance action. The upstream calls
are the ones listed under `GET /flow-balance/{pathId}` on the
[HTTP routes](../api/http-routes.md) page.

### `explain_travel_factor`

| Field | Type | Meaning |
|---|---|---|
| `pathId` | string | path under investigation, only logged |
| `fromLocationCode` | string | seven-segment facility-layout code, e.g. `WH1-STOR-AMB-A07-01-01-A` |
| `toLocationCode` | string | seven-segment facility-layout code |

Calls facility-layout `estimate_travel_distance` and returns `metresM`,
`estimated`, `kind` (`travel_significant` above 60 m, else
`travel_negligible`) and `rationale`. A missing code, or a facility-layout
validation rejection, is a tool error whose text starts with
`invalid input:`. The tool never guesses a location code
([ADR 0009](../adr/0009-explain-travel-factor.md)).

### `detect_stranded_reservation`

| Field | Type | Meaning |
|---|---|---|
| `taskType` | string | `PICK`, `PACK` or `SLAM`; anything else is a tool error (`policy: unknown task type`) |
| `withinSeconds` | integer, optional | window passed to fulfillment-execution `diagnose_stuck_tasks`; 0 means already-expired leases only |
| `sku` | string | SKU suspected of being stranded |
| `minUsableThreshold` | integer | usable quantity at or below which a shortfall counts as correlated |
| `reservationId` | string, optional | reservation the tool may recommend revoking |
| `binId` | string, optional | bin holding that reservation, used for the blast radius |

Upstream calls: fulfillment-execution `diagnose_stuck_tasks`,
inventory-storage `check_availability` (when `sku` is set) and
inventory-storage `get_bin_occupancy` (only when both `reservationId` and
`binId` are set).

Returns `detected`, `action` (`revoke_reservation` or `hold`),
`reservationId`, `rationale`, `evidence[]` (`tool`, `summary`) and
`blastRadius` (`sku`, `binId`, `reservationId`, `quantityFreed`,
`binLines[]`). `revoke_reservation` is recommended only when expired
leases of `taskType` exist, usable stock is at or below the threshold, a
`reservationId` was given and the bin occupancy was read. Every other path
returns `hold`. The tool never calls inventory-storage's
`revoke_reservation` itself.

### `find_master_data_gaps`

| Field | Type | Meaning |
|---|---|---|
| `kind` | string, optional | `unclassified` or `dimension-discrepancy`; omit for both |
| `cursor` | string, optional | `nextCursor` of an earlier incomplete scan |

Same report as `GET /master-data-gaps`: at most 5,000 products per call,
`complete: false` plus `nextCursor` when the bound is hit. An unknown
`kind` is a tool error. A product-master failure is a tool error too: the
report has no partial mode.

### `get_inbound_outlook`

No input. Same four sections as `GET /inbound-outlook`, each with
`omitted`, `complete`, `count` and `items`. It is a tool error only when
every attempted section failed.

### `triage_stuck_transfers`

| Field | Type | Meaning |
|---|---|---|
| `olderThanMinutes` | integer | a transfer is stuck when its state has not changed for longer than this; it must be positive |
| `state` | string, optional | one non-terminal state: `DRAFT`, `PROPOSED`, `APPROVED`, `ALLOCATING`, `ALLOCATED`, `PICKED`, `IN_TRANSIT`, `ARRIVED` |
| `limit` | integer, optional | page size, 0 to 200; 0 uses the network-inventory-planning default |

Calls network-inventory-planning `find_stuck_transfers`. Returns `total`,
`transfers[]` (each with `triage`: `cause`, `summary`, `nextCheck`) and
`causeCount[]`.

### `get_transfer_status`

| Field | Type | Meaning |
|---|---|---|
| `transferId` | string | inter-warehouse transfer id |

Calls network-inventory-planning `get_transfer`. Returns the transfer, its
`audit[]` trail and its `triage`. An unknown id is a tool error whose text
starts with `transfer not found:`.

### `explain_network_imbalance`

No input. Calls network-inventory-planning `simulate_transfer_options` and
returns `advisory`, `asOf`, `imbalanced`, `sites[]` (`balance` is `short`
or `covered`), `summary` and `nextCheck`. It is a tool error while
network-inventory-planning's read models are not fresh. The tool never
proposes a quantity or a route.

### `get_network_order_outlook`

| Field | Type | Meaning |
|---|---|---|
| `orderId` | string | the customer order id to assemble the picture for |

Six sections over the ADR-0025 clients, each with the inbound outlook's
`omitted` / `complete` / `count` / `items` envelope:
`order` (customer-ordering `get_order`: lines and shipment groups),
`tracking` (`get_order_tracking`: per-group promise verdict and packages),
`shipTo` (`get_ship_to`), `promises` (delivery-promise
`list_promises_by_order`, with `get_promise` covering a group the list
missed — or every group when the list call failed), `sourcing`
(order-sourcing `list_assignments` filtered by order) and `journeys`
(shipping-and-tracking `get_journey` per tracking number, at most 20
reads; a failed journey keeps its slot with an `error` field). A section
whose upstream is unconfigured is omitted with `not-configured`; the tool
errors only when every attempted section failed. Registered only when
customer-ordering (the anchor) is configured. No REST route
([ADR 0026](../adr/0026-network-outlook-and-process-path-client.md)).

### `get_network_node_outlook`

| Field | Type | Meaning |
|---|---|---|
| `nodeId` | string | the network node id to assemble the picture for |

Ten sections: `node` (node-topology `get_node` with a summarized
operational profile), `inboundLanes` / `outboundLanes` (`list_lanes` by
destination / origin), `scorecards` (node-performance `get_scorecard`),
`listings` (offer-availability `list_listings` filtered by node, at most
5,000 per call), `inventoryFeed` (`get_inventory_feed` on the freshest
feed the node's listings reference), `vendor` / `vendorScores`
(vendor-connectivity `get_vendor_node` + `get_node_scorecard`, only when
node-topology registered the node under a vendor), `departures`
(linehaul-transportation `list_departures`, origin=node, from=now) and
`waves` (last-mile-delivery `list_waves` for the node's local service
date — only for a `DELIVERY_STATION` node; other nodes carry the explicit
"not a delivery station" omission). Same degradation envelope as the
order outlook; registered only when node-topology (the anchor) is
configured. No REST route
([ADR 0026](../adr/0026-network-outlook-and-process-path-client.md)).

## Tool errors

A tool handler's Go error becomes an MCP result with `isError: true` and
the error text as content (`addTool` returns it to the go-sdk). The text is
the use case's own message, for example
`invalid input: find stuck transfers: olderThanMinutes must be positive`.
This server does not prefix its errors with a kebab-case slug, unlike the
upstream servers that follow the convention in
[ADR 0018](../adr/0018-mcp-tool-error-slug-classification.md).

## Calling the server

The server is stateless, so `initialize` returns no `Mcp-Session-Id` and
every request stands alone:

```bash
curl -s http://localhost:8095/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}'
```

The answer comes back as one `event: message` server-sent event whose
`data:` line holds the JSON-RPC response.

## The upstream tools this agent calls

The outbound side (`internal/adapters/outbound/mcpclient`) is listed per
upstream on [Integration](../ecosystem/integration.md). The LLM reasoner
can call only the tools on `LLM_TOOL_ALLOWLIST`
([Configuration](../operations/configuration.md)).
