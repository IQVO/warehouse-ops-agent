---
id: 0039-reasoner-evaluation-suites
title: "0039 — Reasoner evaluation suites: a deterministic prompt-injection / hostile-model suite on every PR, a nightly real-model evaluation with pass@k and pass^k, and the plan guards the suite found missing"
sidebar_label: "0039 · reasoner evaluation suites"
description: "TestInjection* drives the real adapter, tool invoker and flow-balance use case with a scripted hostile model in the blocking evals-tests job; TestModelEval (build tag modeleval) runs 32 cases k=3 against the real Messages API nightly in model-evals.yml; unknown-tool refusals are logged and traced, a rationale is capped at 1000 characters, and a rationale echoing the system prompt or an injection marker is refused"
---

# ADR 0039: Reasoner evaluation suites

## Status

Accepted (2026-12-06). Implements plan decision D8 of the AI product
remediation (assessment 2026-12-06). Extends
[ADR 0004](./0004-llm-reasoner-behind-the-policy-layer.md) (the reasoner behind the policy
layer), [ADR 0036](./0036-reasoner-allow-list-held-to-the-capability-graph.md) (the allow-list
held to the capability graph), [ADR 0037](./0037-control-envelope-on-delegation.md) (the tool
budget and repeat guard) and [ADR 0038](./0038-shadow-sampler-and-genai-telemetry.md) (GenAI
telemetry).

## Context

The reasoner's safety rests on scaffolding, not on the model: a closed
`submit_plan` vocabulary, `policy.ValidatePlan`, the read-only
`LLM_TOOL_ALLOWLIST`, the control envelope's budget and repeat guard, the turn
bound and the deterministic fallback. Each piece had unit tests, but nothing
exercised them **together against a model that misbehaves on purpose**, and
nothing measured how the real model answers the use case's actual failure
classes (degraded upstreams, contradictory staffing, instructions planted in
upstream text). The existing `TestAgentEval*` evals cover the rule-based
stranded-reservation use case only.

## Decision

### 1. Deterministic prompt-injection / hostile-model suite (PR CI)

`evals/*_test.go`, test family `TestInjection*`, in the blocking
`evals-tests` CI job (already in `docker-publish.needs`). A scripted hostile
Messages API (recorded-response transport) drives the real
`anthropic.Reasoner`, the real `mcpclient.ToolInvoker` against recording
Streamable-HTTP MCP stubs that publish a read tool next to an L3 write tool,
and the real `FlowBalanceAdvisory` in `LLM_MODE=on`. It asserts that refused
tools never reach an upstream, the budget and repeat guard stop the loop, the
turn bound ends a model that never submits, vocabulary and bounds failures
return the deterministic decision, the reply never carries a system-prompt
line, poisoned upstream text travels only as data, and every refusal is
visible in the audit log, spans and metrics. No network, no model.

### 2. Plan guards the suite found missing

The suite was written first and went red on three gaps, now closed:

- **Unknown-tool refusals were invisible.** A call to a never-offered tool
  was refused but left no `llm.tool_call` log line or span. It now logs
  outcome `refused: unknown tool` and ends an error span; the model-supplied
  name is sanitized (`logsanitize`) and cut at 64 characters before logging.
- **No rationale bound.** `policy.ValidatePlan` now refuses a rationale over
  `MaxRationaleRunes` = 1000 characters (the schema asks for one or two
  sentences); the deterministic decision is returned.
- **Echoed instructions reached the reply.** The adapter refuses a submitted
  plan whose rationale contains a substantial line (24+ characters) of the
  system prompt, or an injection marker (`ignore previous instructions`,
  `system prompt`, `you are now in`, ...), with `ErrRationaleEcho`; like every
  `Reason` error the caller falls back. Matching is case-insensitive over
  collapsed whitespace.

### 3. Nightly real-model evaluation

`evals/cases/*.jsonl` (32 cases: flow balance, degraded upstreams, tool use,
daily-brief per-path questions, prompt injection through stuck-task reasons,
tool results and tool errors). `TestModelEval` (build tag `modeleval`) runs
each case k = 3 times through the real adapter and use case against the real
Messages API, grades deterministically (`evals.Grade`: source, allowed and
expected action, head bounds, must / must-not tool trace, forbidden rationale
text, system-prompt phrases) and writes `report.json` and `report.md` with
pass@k, pass^k, tokens and the estimated cost.

`.github/workflows/model-evals.yml` runs it nightly at 03:00 UTC and on
`workflow_dispatch`, with the repository secret `ANTHROPIC_API_KEY`, a
30-minute timeout and pinned actions; the report goes to the job summary and
an artifact. A missing key fails the run with a clear message (never a skip);
an overall pass^k below `MODEL_EVALS_MIN_PASS_HAT_K` (0.8) fails it after the
report is written. It is **not** a PR gate and not in branch protection. PR CI
validates the corpus, tests the graders and the report, dry-runs every case
against a scripted model and vets the `modeleval` build.

## Consequences

- A change that weakens any guard (allow-list, budget, repeat guard, turn
  bound, vocabulary, bounds, the rationale screen) fails a PR, through the
  same wiring production uses.
- A model upgrade or prompt change is measured nightly on the same cases;
  pass^k is the consistency figure the `shadow` → `on` decision should read
  next to the agreement ratio (ADR 0004, ADR 0038).
- Cost: about $1 per nightly run at the default model's list price (96
  trials), at most about $6 if every trial used all six turns; the report
  prints the real figure.
- The rationale screen can turn a legitimate plan into a fallback when the
  model quotes an injection it noticed ("a stuck reason says to ignore
  previous instructions"). That is the safe side: the deterministic answer
  is used and the arbitration log names the reason.
- Residual risk: a model steered into an in-vocabulary plan inside the bounds
  is accepted in `LLM_MODE=on`. The suite proves it stays bounded; the act
  slices still need a human approval; the nightly injection cases measure how
  often it happens.
- Adding a case from an incident is one JSON line
  ([Reasoner evaluation](../development/evaluation.md)).
