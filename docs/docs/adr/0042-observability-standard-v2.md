---
id: 0042-observability-standard-v2
title: "0042: Observability standard v2"
---

# 0042: Observability standard v2

**Status:** Accepted

## Context

The fleet adopted one observability standard (v2) for every deployable. This
agent already had OTLP setup, trace-correlated JSON logs, otelhttp on every
outbound client and one span per tool call. Error texts, which can quote model
answers and upstream responses, still reached logs and span statuses.

## Decision

- Logs and span statuses carry an error class (`internal/application/errdesc`),
  never the error text. A fitness test forbids error text on spans.
- A model-chosen action or plan-validation message is not logged.
- `/healthz` and `/readyz` produce no span, RED metric or request log.
- An MCP `tools/call` the SDK refuses gets a fixed-name error span.
- Request-path log calls use the `*Context` forms, so they carry trace ids.
- No Postgres or Kafka exists here, so those clauses do not apply. No new
  business counter: the agent keeps its arbitration, shadow-sample, GenAI and
  circuit-breaker metrics.

## Consequences

Diagnosing an upstream failure from logs gives the class, tool slug or HTTP
status, not the upstream's wording. API responses and the reasoner audit trail
are unchanged.
