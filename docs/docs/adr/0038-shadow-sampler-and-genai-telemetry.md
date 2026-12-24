---
id: 0038-shadow-sampler-and-genai-telemetry
title: "0038 — Shadow sampler and GenAI telemetry for the reasoner: token and duration histograms per model call, the resolved model name, and a shadow-mode sampler that feeds the agreement counter without organic traffic"
sidebar_label: "0038 · shadow sampler and GenAI telemetry"
description: "gen_ai.client.token.usage and gen_ai.client.operation.duration per Anthropic call, the model resolved once and logged, trigger=request|sampler on the arbitration counters, and an LLM_MODE=shadow-only sampler over the configured path targets and the daily brief every LLM_SHADOW_SAMPLE_INTERVAL"
---

# ADR 0038: Shadow sampler and GenAI telemetry for the reasoner

## Status

Accepted (2026-12-06). Implements plan decisions D1 and D7 of the AI product
remediation (assessment 2026-12-06). Extends
[ADR 0004](./0004-llm-reasoner-behind-the-policy-layer.md) (the reasoner and its shadow-mode
rollout gate), [ADR 0010](./0010-standard-metrics-convention.md) /
[ADR 0013](./0013-warehouse-planning-mcp-client-and-capacity-outlook.md) (metric naming),
[ADR 0011](./0011-reasoner-path-circuit-breaker-timeout-retry.md) (the breaker whose rejection
is one of the error types) and [ADR 0037](./0037-control-envelope-on-delegation.md) (the
control envelope every sampled goal runs under).

## Context

ADR 0004 gates the move from `LLM_MODE=shadow` to `on` on the agreement ratio
(`ops_agent_llm_agreement_total{agree="true"}` over all agreement). Two gaps made that gate,
and the reasoner's cost, hard to read:

1. **No data without traffic.** The agreement counter only moves when someone calls
   `GET /flow-balance/{pathId}` or the `get_flow_balance_exception` MCP tool. In the study
   cluster organic traffic is rare, so the ratio had too few samples to mean anything.
2. **No cost or latency signal.** The adapter read the Messages API response's `model` but
   dropped `usage`. Nothing recorded tokens or call duration, and the boot log printed
   `"model":""` when `LLM_MODEL` was unset, although the adapter actually called
   `claude-sonnet-4-5`.

## Decision

### GenAI client metrics (OpenTelemetry GenAI semantic conventions)

The Anthropic adapter records each Messages API call (one `call`, so bounded retries count as
one operation) on two histograms through `ports.GenAIMetrics`, implemented by
`internal/adapters/outbound/telemetry/genai_metrics.go` on the `warehouse-ops-agent/llm` meter:

| Instrument | Unit | Attributes |
|---|---|---|
| `gen_ai.client.token.usage` | `{token}` | `gen_ai.operation.name="chat"`, `gen_ai.provider.name="anthropic"`, `gen_ai.request.model`, `gen_ai.response.model`, `gen_ai.token.type` (`input`/`output`) |
| `gen_ai.client.operation.duration` | `s` | the same without `gen_ai.token.type`, plus `error.type` on failure |

- Token counts come from the response's `usage` object, and `gen_ai.response.model` from its
  `model` field. A failed call has no usage, so it records duration only.
- `error.type` is a closed set: `timeout`, `http_4xx`, `http_5xx`, `breaker_open`, `transport`.
  The adapter maps every failure onto it, and the telemetry adapter collapses anything else to
  `transport`.
- Bucket boundaries follow the semconv advice (tokens 1…67108864 in powers of 4, seconds
  0.01…81.92 doubling).
- Every label value is bounded. No prompt, tool input, tool result or reply text goes into a
  metric, a span attribute or a log field.

### The resolved model name

`anthropic.New` resolves the model once (`LLM_MODEL`, else `claude-sonnet-4-5`; the default is
unchanged). `Reasoner.Model()` exposes it. The boot log `llm reasoner configured` prints it,
and it is `gen_ai.request.model`. The log can no longer show `""`.

### trigger on the arbitration counters

`ops_agent.llm.arbitrations` and `ops_agent.llm.agreement` gain `trigger`: `request` (an
inbound REST or MCP call, the default) or `sampler`. Adding an attribute does not rename the
Prometheus series, so existing queries keep working; they now sum over both triggers. The
rollout gate can be read for organic traffic alone with `trigger="request"`.

### The shadow sampler

`usecases.ShadowSampler`, wired by `cmd/agent/shadow_sampler.go`:

- **Only in `LLM_MODE=shadow`**, and only when `wireReasoner` actually installed a reasoner. In
  `off` and `on` nothing is built.
- **What it samples.** On every `LLM_SHADOW_SAMPLE_INTERVAL` tick (Go duration, default `15m`,
  at least `1m`), it samples each `DAILY_BRIEF_PATH_TARGETS` entry that has a `pathId`,
  `buildingId` and `shiftId`. Each distinct question is asked once. A sample calls
  `FlowBalanceAdvisory.Execute`, the same path `GET /flow-balance/{pathId}` runs. After the
  paths, the sampler builds the daily brief once. These path targets are the agent's existing
  enumeration of process paths, so there is no separate path list.
- **Each sample is its own goal.** It runs under a fresh control envelope (ADR 0037: goal id,
  tool-call budget, repeat guard, deadline), carries `trigger="sampler"`, and is bounded by
  `LLM_TIMEOUT`. A panic is recovered and counted as an error. No failure stops the loop.
- **Answers are discarded.** What remains is one `llm shadow sample` log line (kind, goal id,
  path, latency, outcome), the `ops_agent.llm.shadow_samples{kind,outcome}` counter, the
  arbitration and agreement counters with `trigger="sampler"`, and the GenAI histograms.
- **Lifecycle.** It runs in its own goroutine, started after `wireReasoner` and before the
  server listens, so it never delays readiness. It stops when `run` returns: its context is
  cancelled after the server drained. The first sample waits one full interval, so a crash
  loop is not also a spend loop.
- **Read-only by construction.** It holds only the flow-balance and daily-brief use cases. It
  has no act slice and no write port. The model keeps the same allow-listed read tools
  (ADR 0036).

`LLM_SHADOW_SAMPLE_INTERVAL` is read in every mode. A malformed or sub-minute value stops
startup, like `APPROVAL_TTL`: it controls a paid call, so it is rejected, never defaulted.
Chart: `llm.shadowSampleInterval` (default `"15m"`), rendered as `LLM_SHADOW_SAMPLE_INTERVAL`.

## Consequences

- **Cost is bounded and visible.** Per replica per interval: one reasoner run per sampleable
  path target, up to `MaxTurns` (6) Messages API calls each, plus the daily brief's MCP reads.
  The brief makes no model call. With the default single target that is at most 24 reasoner
  runs an hour per replica, all recorded on `gen_ai.client.token.usage`.
- **Replicas multiply the samples.** Each replica samples independently, so N replicas take N×
  the samples. That is acceptable for a study cluster at one replica. A leader election would
  be needed before scaling a shadow deployment out.
- **One timeout covers the whole sample.** Each sample's `LLM_TIMEOUT` covers the upstream MCP
  reads and the reasoner together. A request has no such outer bound. So a slow upstream can
  push a sampled reasoner run into `fallback` sooner than a request would. Read
  `trigger="sampler"` fallbacks with that in mind.
- **A tick runs longer than LLM_TIMEOUT.** A tick runs its samples one after another, so it can
  take up to (paths + 1) × `LLM_TIMEOUT`. The interval floor of `1m` keeps ticks from
  overlapping in practice. A tick that overruns delays the next one; the ticker drops missed
  ticks.
- **The daily brief has no reasoner.** Sampling it exercises the read path and keeps the
  sampler's shape aligned with D7, but it adds no agreement data. Its count is
  `ops_agent.llm.shadow_samples{kind="daily_brief"}`.
- **The ports changed.** `ports.ArbitrationMetrics.RecordArbitration` takes `trigger`. Every
  fake and the BDD step that pins the label set were updated, and BDD scenarios assert
  `trigger=request`.
