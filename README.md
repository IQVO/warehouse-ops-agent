# warehouse-ops-agent

[![CI](https://github.com/IQVO/warehouse-ops-agent/actions/workflows/ci.yml/badge.svg?branch=develop)](https://github.com/IQVO/warehouse-ops-agent/actions/workflows/ci.yml?query=branch%3Adevelop) [![coverage gate](https://img.shields.io/badge/coverage%20gate-90%25-brightgreen)](https://github.com/IQVO/warehouse-ops-agent/blob/develop/Makefile) [![Go](https://img.shields.io/badge/go-1.26.10-00ADD8?logo=go&logoColor=white)](https://github.com/IQVO/warehouse-ops-agent/blob/develop/go.mod) [![release](https://img.shields.io/github/v/release/IQVO/warehouse-ops-agent?sort=semver)](https://github.com/IQVO/warehouse-ops-agent/releases) [![docs](https://img.shields.io/badge/docs-iqvo.github.io-blue)](https://iqvo.github.io/warehouse-ops-agent/) [![license](https://img.shields.io/badge/license-MIT-blue)](https://github.com/IQVO/warehouse-ops-agent/blob/develop/LICENSE)


## What this is

A thin, independently-deployable **read-side / decision-support** mechanism
over the warehouse-systems fleet's bounded contexts. It is a **Customer** of
those contexts' published Model Context Protocol (MCP) Open Host Services —
never a new domain context. It owns no aggregate, enforces no new invariant,
and persists no domain state; its "domain" layer is decision **policy**
(correlation rules over facts read from the upstream contexts, plus a
runtime-signals classifier over Prometheus/Loki telemetry).

It holds an outbound MCP client for twenty-eight contexts: the five original ones
(`wes-work-planning`, `fulfillment-execution`, `workforce-management`,
`facility-layout`, `inventory-storage`) and two second-wave ones
(`labor-performance`, `order-management`,
[ADR 0007](./docs/docs/adr/0007-second-wave-outbound-mcp-clients.md)).
`labor-performance` is consumed by the flow-balance utilization overlay
([ADR 0008](./docs/docs/adr/0008-labor-utilization-advisory-correlation.md));
`order-management` feeds the daily brief's promise-health section and
`slotting-optimization` its slot-plan watch
([ADR 0024](./docs/docs/adr/0024-slot-plan-watch-promise-health-and-ppm-client-removal.md)).
The `process-path-management` client was removed (ADR 0024): catalogue
configuration is not an ops signal. `warehouse-planning` (read tools only; its MCP
server is read+write) feeds an optional, fail-open capacity outlook in the
daily brief and has three more read tools wired but unconsumed
([ADR 0013](./docs/docs/adr/0013-warehouse-planning-mcp-client-and-capacity-outlook.md)).
`product-master` (read+write server, eight tools, contract pinned to its published tool
registry; only the read tool `list_products` is called) feeds the master-data gaps report
([ADR 0020](./docs/docs/adr/0020-product-master-mcp-client-and-master-data-gaps.md));
in the k3s cluster warehouse-infra (`helm-values/warehouse-ops-agent.yaml`) sets `PRODUCT_MASTER_MCP_ENDPOINT` to
`product-master-mcp:8090/mcp`, so the report is live there.
`inbound-receiving` (read-only server, contract pinned to its published tool
registry) feeds the inbound outlook
([ADR 0021](./docs/docs/adr/0021-inbound-receiving-mcp-client-and-inbound-outlook.md));
it is off until `INBOUND_RECEIVING_MCP_ENDPOINT` is set.
`network-inventory-planning` (read tools only) feeds the transfer watch
([ADR 0019](./docs/docs/adr/0019-network-inventory-planning-transfer-watch.md)).
`returns-processing` (three read tools) and `exception-management` (four
read tools) — both read-only servers — are wired but not yet consumed by
any use case; each is off until its `RETURNS_PROCESSING_MCP_ENDPOINT` /
`EXCEPTION_MANAGEMENT_MCP_ENDPOINT` is set.
Separately, it hosts the `console-bff` REST
fan-out for `warehouse-console` (ADR 0002/0003). Twelve more clients are wired but not yet consumed (ADR 0025): the ten
retail-network contexts (`customer-ordering`, `delivery-promise`,
`last-mile-delivery`, `linehaul-transportation`, `node-performance`,
`node-topology`, `offer-availability`, `order-sourcing`,
`shipping-and-tracking`, `vendor-connectivity`) plus `task-interleaving`
and `pick-face-replenishment`, each pinned to its upstream's published
tool-registry golden.

See [ADR 0001](./docs/docs/adr/0001-warehouse-ops-agent-placement.md) for
the placement decision this repo embodies. The full documentation
site (business context, DDD placement, API surface, governance note, and
every ADR) is published from `docs/` — see
[iqvo.github.io/warehouse-ops-agent](https://iqvo.github.io/warehouse-ops-agent/)
once the `Docs` GitHub Actions workflow has deployed it, or run it locally
with `cd docs && npm install && npm start`.

## Disclaimer

This project is a domain-driven design study. It is not associated with,
endorsed by or affiliated with any company, and it uses no company's code,
data, logos or trademarks. All names, figures and examples are illustrative
or synthetic.

## Documentation

Published at [iqvo.github.io/warehouse-ops-agent](https://iqvo.github.io/warehouse-ops-agent/).
Sources under [`docs/docs/`](./docs/docs/):

| Area | Pages |
|---|---|
| Overview | [Introduction](./docs/docs/overview/index.md), [Architecture](./docs/docs/overview/architecture.md), [Getting started](./docs/docs/overview/getting-started.md) |
| Operations | [Configuration](./docs/docs/operations/configuration.md), [Runbook](./docs/docs/operations/runbook.md), [Observability](./docs/docs/operations/observability.md), [Troubleshooting](./docs/docs/operations/troubleshooting.md) |
| Development | [Testing](./docs/docs/development/testing.md) |
| API | [HTTP routes](./docs/docs/api/http-routes.md), [API surface](./docs/docs/api-surface.md), [MCP tools](./docs/docs/mcp/tools.md), [MCP governance note](./docs/docs/mcp/governance-note.md) |
| Ecosystem | [Context map](./docs/docs/ecosystem/context-map.md), [Integration](./docs/docs/ecosystem/integration.md) |
| Domain | [Use cases](./docs/docs/ddd/use-cases.md), [Subdomain classification](./docs/docs/ddd/subdomain-classification.md), [DDD artifacts](./docs/docs/ddd/ddd-artifacts.md), [Domain vision](./docs/docs/business-context/domain-vision.md), [Ubiquitous language](./docs/docs/business-context/ubiquitous-language.md) |
| Decisions | [ADR index](./docs/docs/adr/index.md) |

## Guardrails (non-negotiable)

- **No new domain aggregate; no direct DB writes.** This agent writes to any
  bounded context ONLY via that context's existing published write MCP
  tools (a later slice — none is wired yet).
- **Published contracts only.** No cross-repo Go imports of any upstream
  context's packages, ever — only their published MCP tool schemas (and,
  for the console-bff, plain REST). `internal/architecture/architecture_test.go`'s
  `TestNoDirectDependencyOnBoundedContexts` enforces this for the five
  original contexts' module paths plus `warehouse-planning`'s,
  `product-master`'s and `inbound-receiving`'s.
- **Read-only except the act slice, CI-enforced.**
  `internal/architecture/zerowrite/zerowrite_test.go` fails the build if an
  outbound client (`mcpclient`, `restclient`) gains a mutating HTTP method or
  an inbound MCP tool is registered without `ReadOnlyHint: true`. The one
  deliberate exception is the human-confirmed `release_next_work` slice
  ([ADR 0027](docs/docs/adr/0027-act-slice-human-confirmed-work-release.md)),
  pinned by `act_slice_test.go`: REST-only, opt-in, never an MCP tool, never
  reachable by the LLM. A second, equally gated slice,
  `assign_labor` at workforce-management
  ([ADR 0029](docs/docs/adr/0029-labor-reallocation-act-slice.md)), is pinned
  by the same test: the write surface is exactly those two.
- **GitFlow.** `feature/*` branches → PR into `develop`; CI verified green
  before merge. Never commit directly to `main`.
- **Untrusted model input.** Every tool argument this agent accepts (and
  the LLM reasoner's own `submit_plan` output) is validated; unknown enum
  values are rejected, never silently defaulted.

## Architecture

Hexagonal / Ports & Adapters, same shape as the sibling services:

```
cmd/agent/                          composition root (main.go, reasoner.go)
internal/
  domain/policy/                    pure decision-policy layer: flow balance
                                     (E1), stranded reservation (E2), daily
                                     brief (E3), LLM arbitration (ADR 0004),
                                     utilization correlation (ADR 0008),
                                     travel factor (ADR 0009), runtime-signal
                                     threshold classifiers
  application/usecases/             orchestrates policy over ports
  ports/                            OUT: one client interface per upstream
                                     context + TelemetryReader, LogReader,
                                     Reasoner, console-bff REST ports
  adapters/
    inbound/
      http/                           chi router (13 GET routes, see below)
      mcp/                            this agent's own MCP server (up
                                        to 13 read-only tools)
    outbound/mcpclient/             one thin, schema-typed MCP client per
                                     upstream context (28), Streamable HTTP
    outbound/httpclient/            the otelhttp-instrumented http.Client
                                     every outbound adapter uses
    outbound/restclient/            console-bff REST clients: 4 OLTP APIs
                                     + 7 *-reports analytics readers
    outbound/telemetry/             Prometheus HTTP API reader (stub when
                                     PROMETHEUS_URL is unset) + LLM
                                     arbitration metrics
    outbound/logs/                  Loki query_range reader
    outbound/llm/anthropic/         ADR-0004 Reasoner (Anthropic Messages
                                     API with tool use)
  config/                           env-var configuration loader
  observability/                    OTel setup + slog bridge
  architecture/                     arch-go + zero-write fitness tests
```

### Inbound surface

REST (all `GET`, unauthenticated — [ADR 0006](./docs/docs/adr/0006-fleet-wide-auth-removal.md)):
`/healthz`, `/daily-brief`, `/flow-balance/{pathId}`,
`/explain-travel-factor`, `/console/orders/{id}/lifecycle`,
`/console/reports/wms`, `/console/reports/wes`, `/runtime-signals`,
`/master-data-gaps`, `/inbound-outlook`, `/transfer-watch/stuck`,
`/transfer-watch/transfers/{id}`, `/transfer-watch/imbalance`.
MCP at `/mcp` (Streamable HTTP, stateless): `get_daily_brief`,
`list_open_exceptions`, `get_flow_balance_exception`,
`explain_travel_factor`, `detect_stranded_reservation`,
`find_master_data_gaps`, `get_inbound_outlook`, `triage_stuck_transfers`,
`get_transfer_status`, `explain_network_imbalance` (all
`ReadOnlyHint: true`; the last five are registered only when their
optional upstream is configured). Full details:
[HTTP routes](./docs/docs/api/http-routes.md) and
[MCP tools](./docs/docs/mcp/tools.md).

The ddd-crew DDD artifact pack (core domain chart, bounded context canvas,
context map, EventStorming, class / ER / sequence diagrams, and an honest
"no aggregate, no database, no events" record) lives under
[`docs/docs/ddd/`](./docs/docs/ddd/ddd-artifacts.md).

## Configuration

One Streamable-HTTP endpoint per upstream context, read from the
environment (no bearer keys — every upstream MCP server is
unauthenticated). An empty endpoint builds no client (ADR 0023): for the
first eight contexts the use cases report that upstream as unavailable
(explain-travel-factor answers 503 without facility-layout); for the last
four the feature is off. Every outbound HTTP client carries an otelhttp
transport, so traces continue into the upstreams.
Every variable, default and chart value is on the
[Configuration](./docs/docs/operations/configuration.md) page:

| Context | Endpoint env var |
|---|---|
| wes-work-planning | `WES_WORK_PLANNING_MCP_ENDPOINT` |
| fulfillment-execution | `FULFILLMENT_EXECUTION_MCP_ENDPOINT` |
| inventory-storage | `INVENTORY_STORAGE_MCP_ENDPOINT` |
| workforce-management | `WORKFORCE_MANAGEMENT_MCP_ENDPOINT` |
| facility-layout | `FACILITY_LAYOUT_MCP_ENDPOINT` |
| labor-performance | `LABOR_PERFORMANCE_MCP_ENDPOINT` |
| order-management | `ORDER_MANAGEMENT_MCP_ENDPOINT` (daily-brief promise-health section; ADR 0024) |
| warehouse-planning | `WAREHOUSE_PLANNING_MCP_ENDPOINT` |
| product-master | `PRODUCT_MASTER_MCP_ENDPOINT` (unset = client disabled, fail-open; ADR 0020) |
| inbound-receiving | `INBOUND_RECEIVING_MCP_ENDPOINT` (unset = client disabled, fail-open; ADR 0021) |
| network-inventory-planning | `NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT` (unset = client disabled; ADR 0019) |
| slotting-optimization | `SLOTTING_OPTIMIZATION_MCP_ENDPOINT` (unset = no slot-plan watch, fail-open; ADR 0024) |

Plus:

- `AGENT_ADDR` (default `:8095`) — this agent's own listen address, serving
  REST at `/` and its MCP server at `/mcp`.
- `DAILY_BRIEF_PATH_TARGETS` — optional JSON array overriding which process
  paths the daily brief monitors; defaults to the single `pick-zone-a` path
  the e2e-tests bootstrap scenario seeds when unset. A set value that is not
  a valid JSON array of targets, or that is an empty array (`[]`), aborts
  startup with a config error naming the variable (it never silently falls
  back to the default; unset the variable to get the default, ADR 0017).
  Each target may also carry
  optional `planningPathId`, `unitsPerOrder`, `packagesPerOrder` (ADR 0013):
  the warehouse-planning process-path id and workload conversion factors for
  the capacity outlook. There is no default for any of them.
- **Act slice (opt-in, ADR 0027):** `WES_WORK_PLANNING_A2A_URL` — base URL of
  the wes-work-planning A2A agent
  (`http://wes-work-planning-a2a.<ns>.svc.cluster.local:8093/`). Unset (the
  default) = the agent stays read-only and `POST /act/...` answers 503. Set =
  `POST /act/release-next-work/proposals` + `/approvals` (human-confirmed
  release of the next work unit). `APPROVAL_TTL` (Go duration, default `5m`,
  max `1h`; a malformed value aborts startup) is the confirmation token's
  life. `APPROVAL_SIGNING_KEY` (Secret, optional, ≥ 32 bytes) pins the token
  key; unset = an ephemeral per-process key, which needs `replicaCount: 1`.
- **Labor reallocation act slice (opt-in, ADR 0029):**
  `WORKFORCE_MANAGEMENT_A2A_URL` — base URL of the workforce-management A2A
  agent (`http://workforce-management-a2a.<ns>.svc.cluster.local:8093/`; chart
  value `upstreams.workforceManagement.a2aEndpoint`). Unset (the default) =
  `POST /labor-reallocation/...` answers 503. Set (it also needs
  `WORKFORCE_MANAGEMENT_MCP_ENDPOINT`, or startup aborts) =
  `POST /labor-reallocation/proposals` ranks at most three moves and
  `POST /labor-reallocation/proposals/{proposalId}/approvals` delegates ONE
  human-approved move (the old `.../approve` path is a deprecated alias until
  2027-02-10, ADR 0031). Every act POST needs an `Idempotency-Key` header
  (ADR 0030); each problem type it can answer has a replay class (ADR 0033):
  FINAL and OUTCOME refusals (and every success) are stored and replayed
  under the same key, RETRYABLE ones (a propose the peers' current state
  does not support) release the key so the same key retries. The read-only MCP tool `labor_reallocation_outlook`
  (authority L2, no token) needs only the MCP endpoint. The same
  `APPROVAL_TTL` / `APPROVAL_SIGNING_KEY` apply.
- **Advisory exception context (opt-in, ADR 0028):**
  `EXCEPTION_MANAGEMENT_A2A_URL` — base URL of the exception-management A2A
  agent (`http://exception-management-a2a.<ns>.svc.cluster.local:8093/`).
  When set, every successful release proposal also carries an
  `exceptionContext` object (`ok` with the open count and the top cases, or
  `unavailable` if the peer fails or takes over 3 s); it is read-only,
  advisory and never changes whether a token is minted. Unset (the default) =
  `exceptionContext.status` is `disabled` and nothing else changes. A value
  that is not an absolute `http(s)` URL aborts startup.
- `CAPACITY_OUTLOOK_HORIZON` (Go duration, default `8h`) — how far ahead the
  daily brief's warehouse-planning capacity window extends; only meaningful
  when `WAREHOUSE_PLANNING_MCP_ENDPOINT` is set (unset = no outlook, no
  client, brief unchanged).
- `INBOUND_STALE_RECEIPT_AGE` (Go duration, e.g. `6h`, **no default**) — the
  age past which an Open inbound-receiving receipt counts as stale in the
  inbound outlook (ADR 0021). Unset, zero or unparseable = not configured:
  the outlook's `staleReceipts` section is then omitted with that reason
  rather than guessing a threshold. Only meaningful when
  `INBOUND_RECEIVING_MCP_ENDPOINT` is set.
- `SLOT_PLAN_STALE_AGE` (Go duration, default `24h`) — the approval age
  past which an Approved slot plan with unexecuted moves is flagged in the
  daily brief's `slotPlanWatch` section (ADR 0024). Only meaningful when
  `SLOTTING_OPTIMIZATION_MCP_ENDPOINT` is set.
- `PROMETHEUS_URL`, `LOKI_URL` — back `GET /runtime-signals`. An unset
  `LOKI_URL` (or a failing Loki query) lists `loki` in `unavailableSources`;
  an unset `PROMETHEUS_URL` falls back to a no-op stub reader, so metrics
  read as zero (`normal`) rather than unavailable — only a failing
  Prometheus query lists `prometheus`.
  `RUNTIME_SIGNALS_NAMESPACE` (default `warehouse-systems`) scopes the Loki
  query; `RUNTIME_SIGNALS_SERVICES` (comma-separated) defaults to eight
  backend contexts (order-management, inventory-storage, wes-work-planning,
  fulfillment-execution, workforce-management, facility-layout,
  labor-performance, process-path-management; `internal/config/config.go`).
  product-master, warehouse-planning and the network contexts are not in
  that default: list them in the override to include them.
- console-bff REST base URLs: `ORDER_MANAGEMENT_REST_URL`,
  `INVENTORY_STORAGE_REST_URL`, `WES_WORK_PLANNING_REST_URL`,
  `FULFILLMENT_EXECUTION_REST_URL` (defaults `localhost:8086/8082/8083/8084`),
  and seven `*_REPORTS_REST_URL` vars for the analytics dashboards
  (defaults `localhost:8101`–`8107`). See `internal/config/config.go`.
- `CORS_ALLOWED_ORIGINS` (default `http://localhost:5173`), `LOG_LEVEL`,
  and the standard `OTEL_EXPORTER_OTLP_ENDPOINT` / `OTEL_SERVICE_NAME` /
  `SERVICE_VERSION` / `ENVIRONMENT`.

### Model-backed reasoner (ADR 0004)

`GET /flow-balance/{pathId}` can consult a real LLM behind the policy layer.
The deterministic `policy.Decide` always runs first; `LLM_MODE` decides what
the model's plan may do with its result:

| `LLM_MODE` | behaviour |
|---|---|
| `off` (default) | model never called; pre-ADR-0004 behaviour byte-for-byte |
| `shadow` | model called, plan logged and counted (`ops_agent_llm_agreement_total{agree}`), deterministic decision returned |
| `on` | a valid plan replaces action/heads/rationale; deterministic decision is the fallback on error, timeout or out-of-vocabulary output (`source=fallback` in the log line) |

The model's ONLY actuators are MCP read tools: `LLM_TOOL_ALLOWLIST`
(comma-separated `<upstream>/<tool>`, default = the five read tools the
deterministic path already uses) is invoked through the same `mcpclient`
sessions as everything else, every call schema-validated
upstream and logged as `llm.tool_call`. It answers only through a
`submit_plan` tool whose schema is the policy package's closed action
vocabulary; `policy.ValidatePlan` rejects anything else. For the two yard
upstreams (`dock-scheduling`, `yard-management`, off unless their endpoints are
set, ADR 0032) the allow-list is held to each upstream's pinned read tools:
naming a yard write tool aborts boot.

Env: `ANTHROPIC_API_KEY` (required unless `off`; startup fails loudly
otherwise), `LLM_MODEL` (default `claude-sonnet-4-5`), `LLM_TIMEOUT`
(default `8s`), `LLM_BASE_URL` (tests/proxies),
`LLM_SHADOW_SAMPLE_INTERVAL` (default `15m`, at least `1m`). An unrecognised
`LLM_MODE` is a startup error, never a silent `off`.

In `shadow` mode a background sampler asks flow balance for each configured
path target plus the daily brief every `LLM_SHADOW_SAMPLE_INTERVAL`, so the
agreement counter fills without organic traffic (`trigger="sampler"`). Every
Anthropic call records `gen_ai.client.token.usage` and
`gen_ai.client.operation.duration` (ADR 0038).

## Helm chart

`charts/warehouse-ops-agent` deploys the agent image
(`ghcr.io/iqvo/warehouse-ops-agent`) to the k3s cluster (kube context `k3s-multipass`; kind is banned in warehouse-infra, its ADR 0011): one
replica, a dedicated service account, and a non-root pod (`runAsNonRoot`,
`runAsUser` 1000, no privilege escalation). Two CI jobs gate it: `helm-lint`
runs `ct lint --charts charts/warehouse-ops-agent` and `chart-tests` runs the
render assertions in `charts/warehouse-ops-agent/tests/render_test.sh`. The
chart publishes to GHCR only from `main` (the `release` job attaches the
`.tgz` to the GitHub Release).

## Quality gate

```
make check          # fast pre-commit bundle: fmt-check vet build lint test
make check-all      # + coverage (90% gate) + arch-test + bdd (pre-push gate)
make bdd            # godog/Gherkin acceptance suite (features/, ADR 0022)
make mutation-fast  # gremlins once per ./internal/domain/*/ package (CI's blocking mutation job)
make vuln           # govulncheck ./...
```

`lefthook install` once to activate the pre-commit/pre-push git hooks.

## Running it

Deployed by `warehouse-infra` (Helm values `helm-values/warehouse-ops-agent.yaml`,
image tag operator-pinned in `terraform/terraform.tfvars`); it reads an
Anthropic API key from the `warehouse-ops-agent-anthropic` Secret. Locally:
`go run ./cmd/agent` with the same env as the chart's configmap (see
Configuration below) and an `ANTHROPIC_API_KEY` in the environment.

## Status

Shipped on `develop` (read-only recommendations, plus the two opt-in, human-gated act slices at the end of this list):

- **E3 daily brief** — `GET /daily-brief`, `get_daily_brief`,
  `list_open_exceptions`: backlog (wes), staffing gap (workforce-management),
  queue depth and stuck tasks (fulfillment-execution), grouped by
  facility-layout site. A path is an open exception only when at least two
  independent signals correlate; an unavailable upstream degrades that
  path to a typed partial result.
- **E1 flow-balance exception** — `GET /flow-balance/{pathId}`,
  `get_flow_balance_exception`, with the optional ADR-0004 LLM reasoner and
  the ADR-0008 labor-utilization overlay.
- **explain_travel_factor** (ADR 0009) — `GET /explain-travel-factor`,
  `explain_travel_factor`. A facility-layout tool rejection whose error text
  starts with a validation slug (`<slug>: <detail>` fleet convention —
  `malformed-*`, `invalid-*`, `*-required`, `validation-failed`,
  `missing-location-code`) is a 400; every other rejection, slug-less
  legacy text included, stays 502 (ADR 0018).
- **E2 stranded-reservation exception** — `detect_stranded_reservation`:
  correlates fulfillment-execution's expired-lease tasks with
  inventory-storage's usable-stock shortfall for one SKU into a ranked
  `revoke_reservation`-or-`hold` recommendation, with a mandatory blast
  radius before any revoke is recommended.
- **console-bff** (ADR 0002/0003) — order lifecycle and WMS/WES report
  dashboards.
- **Runtime signals** — `GET /runtime-signals`: per-service Istio 5xx rate
  and p99 latency from Prometheus plus error-log counts from Loki, classified
  by `policy.ClassifyErrorRate` (warning ≥ 1%, critical ≥ 5%) and
  `policy.ClassifyLatencyP99` (warning ≥ 1000 ms, critical ≥ 3000 ms).
- **Master-data gaps** (ADR 0020) — `GET /master-data-gaps` /
  `find_master_data_gaps`: product-master products that are unclassified or
  whose declared and measured dimensions disagree (product-master's own
  discrepancy flag), read through `list_products`. Off (503 / tool absent)
  unless `PRODUCT_MASTER_MCP_ENDPOINT` is set; warehouse-infra sets it in the
  k3s cluster.
- **Inbound outlook** (ADR 0021) — `GET /inbound-outlook` /
  `get_inbound_outlook` (no arguments): ASNs awaiting arrival (Registered;
  `overdue` once their own expected arrival has passed), dock appointments in
  the next 24 h (Booked or CheckedIn), Open receipts older than
  `INBOUND_STALE_RECEIPT_AGE`, and receipts closed with discrepancies today
  (the agent's local calendar day), read through `list_asns`,
  `list_appointments` and `list_receipts`. Sections fail independently: each
  carries `omitted` (why it is missing; not "nothing to report") and
  `complete` (false = the 5,000-record scan bound was hit). Off (503 / tool
  absent) unless `INBOUND_RECEIVING_MCP_ENDPOINT` is set.
- **Transfer watch** (ADR 0019) — `GET /transfer-watch/stuck`,
  `/transfer-watch/transfers/{id}`, `/transfer-watch/imbalance` and the MCP
  tools `triage_stuck_transfers`, `get_transfer_status`,
  `explain_network_imbalance` over network-inventory-planning's read tools.
  Off (503 / tools absent) unless `NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT`
  is set.

- **Act slice 1: release the next work unit** (ADR 0027) —
  `POST /act/release-next-work/proposals` (reads only, mints a confirmation
  token) and `POST /act/release-next-work/approvals` (consumes the token,
  delegates `release_next_work` to wes-work-planning over A2A). Off (503) unless
  `WES_WORK_PLANNING_A2A_URL` is set.
- **Act slice 2: labor reallocation** (ADR 0029) —
  `POST /labor-reallocation/proposals` and
  `POST /labor-reallocation/proposals/{proposalId}/approvals` (delegates ONE move
  to workforce-management's `assign_labor` over A2A), plus the token-less
  `labor_reallocation_outlook` MCP tool. Off (503) unless
  `WORKFORCE_MANAGEMENT_A2A_URL` is set.

Those four REST routes are the only writes, REST-only, never an MCP tool,
never reachable by the LLM; the gate is an HMAC confirmation token, not caller
authentication (see the
[governance note](./docs/docs/mcp/governance-note.md)).

## Observability

Telemetry is wired through internal/observability (OTel): server spans for the
HTTP surface, stdout structured logs, and Prometheus/Loki read clients for the
runtime-signals classifier. Relevant env vars live in the Configuration table.

## Architecture Decision Records

The ADR index lives at [docs/docs/adr/index.md](docs/docs/adr/index.md) — 27
decisions (outbound MCP client adoptions per context, correlator policies,
model-backed reasoner).

## License

MIT — see [LICENSE](LICENSE).
