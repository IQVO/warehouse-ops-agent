---
id: testing
title: Testing
sidebar_label: Testing
description: The warehouse-ops-agent test pyramid as it exists in the repo — unit tests, godog/Gherkin acceptance features, MCP tool-selection evals, architecture fitness and zero-write tests, mutation testing — with the exact make targets, local hooks and CI jobs.
---

# Testing

Everything in this repo runs with plain `go test` and no external
service: there is no database, no Kafka and no live MCP server to start.
Upstreams are replaced by fakes (Go interfaces), by `httptest` servers or
by in-process Streamable HTTP MCP stubs. No test in `make test`, `make
check-all` or PR CI calls the real Anthropic API; the one exception is the
nightly real-model evaluation (`make model-evals`, build tag `modeleval`,
[Evaluation](./evaluation.md)), which never runs on a pull request.

## The pyramid

| Layer | Where | What it proves | Command |
|---|---|---|---|
| Domain unit tests | `internal/domain/policy/*_test.go` | the pure decision rules: flow balance, daily-brief exception correlation, stranded reservation, travel factor, utilization overlay, capacity outlook, master-data gaps, inbound outlook, transfer triage and imbalance, runtime-signal thresholds, LLM plan validation and arbitration | `make test` |
| Use-case unit tests | `internal/application/usecases/*_test.go` | fan-out and degradation with fake ports (`fakes_test.go`), including `end_to_end_resilience_test.go` and `flow_balance_llm_test.go` (shadow/on/off arbitration with a fake reasoner) | `make test` |
| Adapter tests | `internal/adapters/inbound/{http,mcp}/*_test.go`, `internal/adapters/outbound/{httpclient,mcpclient,restclient,telemetry,logs,llm/anthropic}/*_test.go` | REST status mapping, CORS, MCP tool registration and errors; the outbound clients' wire format against `httptest` and in-process MCP servers; every outbound client sends the caller's `traceparent` (`*_PropagatesTraceContext`, fixture `httpclient/httpclienttest`); the Anthropic adapter's retry, timeout, breaker and tool-argument validation against a fake API | `make test` |
| Config and composition root | `internal/config/config_test.go`, `cmd/agent/main_test.go` | env parsing and its fail-fast cases; every MCP client is built only when its endpoint is set and the use cases degrade without it (ADR 0023); the startup route list comes from the router | `make test` |
| Acceptance (BDD) | `features/*.feature`, driven by `features_test.go` and the `steps_*_test.go` / `fakes_*_test.go` files at the module root | black-box scenarios against the **real** chi router and the real use cases, with fake outbound adapters ([ADR 0022](../adr/0022-godog-bdd-acceptance-tests.md)) | `make bdd` |
| MCP tool-selection evals | `internal/adapters/outbound/mcpclient/agent_selection_eval_test.go` (`TestAgentEval_*`) | that the stranded-reservation use case calls exactly the right sibling tools, with the right arguments, in the right order, through the real `mcpclient` adapters against recording Streamable HTTP stubs; no LLM involved | `go test ./internal/adapters/outbound/mcpclient/... -race -run '^TestAgentEval' -v` |
| Prompt-injection / hostile-model suite | `evals/*_test.go` (`TestInjection*`) | that the reasoner's scaffolding holds whatever the model answers: a scripted hostile Messages API drives the real anthropic adapter, the real `mcpclient.ToolInvoker` against recording MCP stubs and the real flow-balance use case; unknown and write tools never reach an upstream, budget and repeat guard hold, out-of-bounds plans fall back, the reply never carries the system prompt ([ADR 0039](../adr/0039-reasoner-evaluation-suites.md)) | `make evals` |
| Model-eval corpus and harness | `evals/cases/*.jsonl`, `evals/{case,grade,report}.go`, `evals/grade_test.go`, `evals/modeleval_dryrun_test.go` | the nightly cases parse and validate, the graders and the pass@k / pass^k report, and a dry run of every case against a scripted model | `make evals` |
| Architecture fitness | `internal/architecture/*_test.go` | the hexagonal dependency rules (arch-go), the MCP adapter rule, no auth middleware, no struct tags in the domain, CloudEvents-only and replay-consumer sensors, every outbound `http.Client` built by `httpclient.New` with the otelhttp transport (`TestOutboundHTTPClientsUseOtelhttp`) | `make arch-test` |
| Zero-write guardrail | `internal/architecture/zerowrite/*_test.go` | no outbound client uses a mutating HTTP method, every MCP client calls only read tools (product-master and inbound-receiving pinned to their tool lists), and every tool this server registers carries `ReadOnlyHint`; `act_slice_test.go` pins the act slices to exactly the two propose/approve route pairs plus the deprecated `.../approve` alias (five `POST` routes, ADR 0031) and the two A2A write verbs (`ReleaseNextWork`, `AssignLabor`) | `make arch-test` |
| Mutation | `gremlins` once per `./internal/domain/*/` package | the domain tests actually kill mutants | `make mutation-fast` |

At the time of writing the repo holds 280 `func Test...` functions across
its `_test.go` files.

### Acceptance features

20 feature files hold **196** `Scenario`/`Scenario Outline` blocks (43 of them
outlines; `git grep -c -E "^[[:space:]]*Scenario" -- features`). With the
outline examples expanded, `make bdd` runs **305** scenarios and 2380 steps
(`305 scenarios (305 passed)`, `2380 steps (2380 passed)`, godog's own summary
from `go test . -run TestFeatures -count=1 -v`). No scenario is tagged
`@known-bug` today; the harness still excludes that tag by default
(`BDD_TAGS` defaults to `~@known-bug`, `BDD_TAGS=@known-bug` runs only such
scenarios and they must fail).

| Feature file | Scenario blocks | Executed | What it pins |
|---|---|---|---|
| `console_reports.feature` | 11 | 12 | the WMS and WES report dashboards |
| `console_read_model_rules.feature` | 6 | 9 | the console read model's edges: `to` equal to `from`, a half-open window, one task lookup per work unit, `packageSealed` only from a completed SLAM task |
| `flow_balance.feature` | 12 | 24 | the E1 flow-balance advisory |
| `decision_rules.feature` | 18 | 26 | the daily-brief signal correlation, the flow-balance decision table, the utilization overlay thresholds (ADR 0008), arbitration |
| `llm_arbitration.feature` | 10 | 16 | the LLM reasoner behind the policy layer |
| `reasoner_resilience.feature` | 8 | 8 | the reasoner path's breaker, timeout and retry |
| `daily_brief.feature` | 8 | 8 | the E3 daily brief |
| `signal_and_report_edges.feature` | 19 | 34 | runtime-signal thresholds, inbound-outlook and master-data-gap bounds |
| `explain_travel_factor.feature` | 8 | 12 | travel-factor advisory |
| `inbound_outlook.feature` | 8 | 8 | inbound outlook |
| `master_data_gaps.feature` | 8 | 8 | master-data gaps |
| `runtime_signals.feature` | 6 | 10 | runtime signals |
| `order_lifecycle.feature` | 7 | 9 | order lifecycle read model |
| `http_conventions.feature` | 7 | 17 | conventions shared by every route |
| `mcp_surface_rules.feature` | 9 | 22 | the agent's own MCP server: `list_open_exceptions`, the stranded-reservation rules, read-only tools |
| `transfer_watch.feature` | 10 | 16 | transfer watch |
| `transfer_watch_rules.feature` | 7 | 19 | triage by state (an unknown state is `unclassified`, ADR 0019), parameter bounds, imbalance ordering |
| `labor_reallocation.feature` | 20 | 22 | the labor-reallocation act slice (ADR 0029) |
| `labor_reallocation_rules.feature` | 5 | 10 | skip reasons, move budget, ranking, token expiry |
| `release_next_work_rules.feature` | 9 | 15 | the release-next-work act slice (ADR 0027): when a token is minted, the refusal shapes, approve outcomes |
| **20 files** | **196** | **305** | |

The `*_rules.feature` files and `signal_and_report_edges.feature` pin rules
written in the documentation; their steps are in `steps_doc_rules_test.go`.

`TestFeatures` runs godog with `Strict: true`, so an undefined or pending
step fails the suite. It pins `CORS_ALLOWED_ORIGINS` to empty (the console
default) and discards the use cases' warning logs. To run one feature:

```bash
go test . -run 'TestFeatures/The_WMS_dashboard' -v
```

### What is absent, and why

| Fleet test type | Status here |
|---|---|
| Integration tests with testcontainers | not needed: nothing to containerise (no Postgres, no Kafka). The `-tags=integration` tests (`internal/adapters/inbound/mcp/streamable_http_integration_test.go`, `internal/adapters/outbound/mcpclient/mcpclient_integration_test.go`) boot real MCP Streamable HTTP endpoints in-process, never behind an env var or `t.Skip`. `TestPostgresIntegrationTestsUseTestcontainers` passes because none of them opens a database. |
| Contract tests (schemathesis) | none yet. `apis/openapi.yaml` is linted (`api-lint`) and rendered into the generated REST reference (`docs-api-drift`), but not property-tested against the running binary. |
| AsyncAPI catalogue | `TestEventCatalogueMatchesContract` skips with `no apis/asyncapi.yaml: nothing to compare`; the agent publishes no events. |
| Live-LLM evals in PR CI | none by design: every PR-time reasoner test uses a fake Anthropic server. The real-model evaluation runs nightly in `model-evals.yml` ([Evaluation](./evaluation.md)). |

## Coverage

| Where | Command | `-coverpkg` | Gate |
|---|---|---|---|
| `make coverage` (local, part of `make check-all`, and the CI `test` job's coverage step) | `go test ./... -race -coverprofile=coverage.out -coverpkg=$(COVERPKG)` | `./internal/domain/...,./internal/application/...,./internal/adapters/inbound/...` | 90 % (`COVERAGE_THRESHOLD`) |

The Makefile is the single source of the coverage scope and threshold
(gap 16d): the CI `test` job runs `make coverage` instead of its own
`go test -coverpkg=...` command, which had drifted to
`./internal/domain/...,./internal/application/...` only. `repo_lint.py`
rule R11 (CI `guide-lint` job) fails a PR whose workflow passes
`-coverpkg` itself, or whose Makefile gate no workflow runs. The local
run on this branch printed `Coverage: 97.9% (gate: 90%)`.

## Mutation testing

`make mutation-fast` (the CI `mutation-fast` job and the weekly `mutation`
job) runs `gremlins unleash` once per package of the Makefile's
`MUTATION_FAST_PKGS` (every `./internal/domain/*/` package: `approval`,
`authority`, `capabilitygraph`, `controlenvelope`, `policy`) with
`workers: 1` and `timeout-coefficient: 30`; each package fails below:

| Threshold | Value | Meaning |
|---|---|---|
| `efficacy` | 80 | killed / (killed + lived) |
| `mutant-coverage` | 96 | (killed + lived) / total |

`.gremlins.yaml` records the per-package measurement of 2026-12-19
(gremlins v0.6.0; `MUTATION.md` has before/after and every survivor):
`approval`, `capabilitygraph` and `controlenvelope` at 100 % / 100 %,
`authority` with no mutants, and `policy`, the weakest, at 91.75 %
efficacy and 96.92 % mutant coverage (289 killed, 26 lived, 10 not
covered). gremlins fails when the measured
value is **at or below** the threshold, so the thresholds sit just under
the baseline. Install the pinned version with
`go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0`.

## Model-based tests

`PBT.md` (section "Model-based coverage") classifies every domain package
and lists its property tests, following the fleet rule
`.claude/rules/fleet/property-and-fuzz-testing.md`. The model-based rapid
tests (`TestActSlicesModelProp`, `TestIdempotentActSliceModelProp`,
`TestSignerTokenLifecycleModelProp`, `TestEnvelopeDelegationChainProp`)
each run random command sequences against an independent model and check
every return, error and invariant, with a `...Coverage` twin that fails
when an action never ran. `make prop` runs every property test at 1000
checks per property (only the packages that import rapid).

## Make targets

| Target | Runs |
|---|---|
| `make build` | `go build ./...` |
| `make vet` | `go vet ./...` |
| `make fmt` / `make fmt-check` | `gofmt -w .` / fail if any file is not gofmt-clean |
| `make lint` | `golangci-lint run ./...` (CI pins v2.13.1) |
| `make test` | `go test ./... -race` |
| `make coverage` | coverage run plus the 90 % gate |
| `make bdd` | `go test ./... -run TestFeatures -v` |
| `make evals` | the `TestAgentEval` tool-selection evals, `go vet -tags modeleval ./evals/...`, and every test in `./evals` (injection suite, corpus, graders, dry run) |
| `make model-evals` | the nightly real-model evaluation (`-tags modeleval`); needs `ANTHROPIC_API_KEY`, costs tokens |
| `make arch-test` | `go test ./internal/architecture/... -v` |
| `make mutation-fast` | `gremlins unleash <pkg> --workers 1 --timeout-coefficient 30` for each `./internal/domain/*/` package |
| `make vuln` | `govulncheck ./...` |
| `make check` | `fmt-check vet build lint test` |
| `make check-all` | `check coverage arch-test bdd` |
| `make check-fast` | `fmt-check vet arch-test` plus the tests of changed packages (agent Stop hook) |
| `make guide-lint` / `make harness-test` | lint the agent guides / test the agent hooks |

## Local hooks (lefthook)

`lefthook.yml`, activated once with `lefthook install`:

| Hook | Runs |
|---|---|
| `pre-commit` | `make fmt-check`, `make vet`, `make lint` |
| `pre-push` | `make check-all` |

## CI jobs

`.github/workflows/ci.yml` runs on push and pull request to `main` and
`develop`, weekly on Monday 06:00 UTC, and on manual dispatch.

| Job | Runs | When |
|---|---|---|
| `lint` | golangci-lint v2.13.1 | every push and PR |
| `guide-lint` | `scripts/harness/guide_lint.py`, `repo_lint.py` (R1-R7 and R11; R11 = coverage scope only in the Makefile), `test_hook.py`, `test_repo_lint.py` | every push and PR |
| `complexity` | golangci-lint with only `gocyclo,gocognit,cyclop,funlen,nestif`, plus an informational gocyclo report (over 10; the gate is 15) | every push and PR |
| `test` | `go build`, `go vet`, then `make coverage` (`go test ./... -race` with the Makefile's coverage scope and 90 % gate), uploads `coverage.out` | every push and PR |
| `bdd` | `go test ./... -run TestFeatures -v` | every push and PR |
| `evals-tests` | `go test ./internal/adapters/outbound/mcpclient/... -race -run '^TestAgentEval' -v`, the prompt-injection suite `go test ./evals/... -race -run '^TestInjection' -v`, then `go vet -tags modeleval ./evals/...` and the corpus, grader and dry-run tests; blocking, and in `docker-publish.needs` | every push and PR |
| `arch-test` | `go test ./internal/architecture/... -v` | every push and PR |
| `mutation-fast` | `make mutation-fast`: gremlins v0.6.0 once per `./internal/domain/*/` package | every push and PR (blocking) |
| `vuln` | govulncheck v1.1.4 | every push and PR |
| `drift` | deadcode, `go mod tidy -diff`, coverage-quality (`scripts/coverage-quality.py` over coverage plus gremlins output); opens or closes a `harness:red` issue on scheduled runs | schedule and manual dispatch only |
| `helm-lint` | chart-testing `ct lint` on `charts/warehouse-ops-agent` | PRs into `main` only |
| `chart-tests` | `charts/warehouse-ops-agent/tests/render_test.sh` (helm v3.16.4): the ConfigMap is mounted with `envFrom`, `config.corsAllowedOrigins` renders as `CORS_ALLOWED_ORIGINS` only when set, `config.logLevel=warning` passes through | every push and PR |
| `trivy-scan` | builds the image and scans it; blocks on fixable CRITICAL/HIGH | PRs into `main` only |
| `docker-publish` | multi-arch image to GHCR, cosign signature, SPDX SBOM attestation | push to `main` only |
| `release` | next `vX.Y.Z` tag, image re-tag, Helm chart push to `oci://ghcr.io/iqvo`, GitHub release | push to `main` only, after `docker-publish` |

On a PR into `develop`, `drift`, `helm-lint`, `trivy-scan`,
`docker-publish` and `release` show as skipped by design.

Other workflows: `model-evals.yml` (nightly 03:00 UTC and manual dispatch:
the real-model evaluation, never on a pull request, not in branch
protection, see [Evaluation](./evaluation.md)), `codeql.yml` (push and PR to `main`/`develop`, weekly),
`scorecard.yml` (push to `develop`, weekly), `ai-review.yml` (advisory
review on PRs into `develop`) and `docs.yml`, which builds this site on every pull request that touches
`docs/**` (build only, nothing is published) and builds and deploys it on
push to `main` or manual dispatch. Run `npm run build` in `docs/` to catch
a broken sidebar id, link or MDX before pushing.

## Writing a new test

- A new decision rule goes in `internal/domain/policy` with a table test;
  it raises the mutation baseline, so run `make mutation-fast`.
- A new route or tool gets a Gherkin scenario in `features/` and steps in
  the matching `steps_*_test.go`; wire any new fake in `fakes_*_test.go`.
- A new outbound MCP tool must be a read tool, or
  `TestMCPClientsCallOnlyReadTools` fails.
- A new inbound MCP tool must set `ReadOnlyHint: true`, or
  `TestNoMutatingToolAnnotationInMCPServer` fails.
