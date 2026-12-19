# Mutation testing

> gremlins v0.6.0, thresholds in `.gremlins.yaml` (plain numbers: efficacy 80, mutant-coverage 96; gremlins fails
> when the measured value is `<=` the threshold). Run: `make mutation-fast` (CI `mutation-fast` on every PR and push,
> and the weekly `mutation` job). Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md` section 4.

## What runs

`make mutation-fast` loops `gremlins unleash <pkg> --workers 1 --timeout-coefficient 30` over every package in
`MUTATION_FAST_PKGS` (`$(sort $(wildcard ./internal/domain/*/))`), and each package must pass the thresholds on its
own. Until wave 2 CI ran ONE aggregate `gremlins unleash ./internal/domain`, so a strong package could carry a weak
one. A new domain package is gated automatically. CI runs the loop under `ulimit -v 4000000` (a runaway loop
mutant then counts as KILLED; macOS cannot set that limit and reports it TIMED OUT, which neither ratio counts).
The job timeout went from 15 to 30 minutes. Both class-A packages (`approval`, `controlenvelope`; see PBT.md
"Model-based coverage") are in the loop, and so are the class-B ones.

## Per package (measured 2026-12-19, macOS, private GOCACHE after `go clean -testcache`)

| Package | Before (origin/develop) killed / lived / not covered | efficacy / coverage | After (this branch) killed / lived / not covered | efficacy / coverage |
|---|---|---|---|---|
| `internal/domain/approval` | 62 / 1 / 0 | 98.41 / 100.00 | 63 / 0 / 0 | 100.00 / 100.00 |
| `internal/domain/authority` | no mutants (one `switch` predicate and constants) | n/a, exit 0 | no mutants | n/a, exit 0 |
| `internal/domain/capabilitygraph` | 15 / 0 / 0 | 100.00 / 100.00 | 15 / 0 / 0 | 100.00 / 100.00 |
| `internal/domain/controlenvelope` | 19 / 0 / 0 | 100.00 / 100.00 | 19 / 0 / 0 | 100.00 / 100.00 |
| `internal/domain/policy` | 282 / 33 / 10 (2 timed out) | 89.52 / 96.92 | 289 / 26 / 10 (2 timed out) | 91.75 / 96.92 |

Every package passes 80 / 96 on its own, before and after; no threshold was changed.

Killed by the new tests:
- approval `approval.go:159` CONDITIONALS_BOUNDARY (`len(token) > maxTokenLen`): `TestTokenLengthBoundaryIsInclusiveProp`
  mints a genuine 4096-character token.
- policy `utilization_correlation.go:104/105/106/114/135/144/156` (the threshold and idle-share arithmetic the old
  `.gremlins.yaml` comment named as follow-up): `TestCorrelateUtilizationMatchesTheDecisionTableProp`.

## Remaining survivors in policy (gate passes; recorded for the next hardening pass)

- Tie-break comparators behind a `!=` guard on unique keys are equivalent (`<` vs `<=` cannot differ when the keys
  are never equal): `transfer_imbalance.go:99/101/103` (`siteBefore`, sites unique), `transfer_triage.go:186/188`
  (`TallyCauses`, map keys unique), `wes_edge_watch.go:146/148` (`openReplenishmentCountBefore`, priorities unique).
- `runtime_signals.go:88` (`rank(a) > rank(b)` in `worse`): equivalent, because `Severity` only replaces `sev` with an
  equal-ranked value when `>=`, which changes nothing.
- NOT COVERED (10 of 325, which caps mutant-coverage at 96.92): inside tagless `switch { case ...: }`
  (coverage-profile artefact, cover does not instrument `case` expressions) `yard_dock_brief.go:346/348/350`
  (`cmpDue`) and `reschedule_proposal.go:81`; a `const` expression `inbound_outlook.go:38`; and two branches no
  policy test executes, `dailybrief.go:235/245`.
- Killable, not yet written (example-tested read-model summaries, PBT.md "Model-based coverage"):
  `dailybrief.go:230/233/239/241`, `flow_balance.go:256/297`, `inbound_outlook.go:121/145/170/200`,
  `reschedule_proposal.go:85/93/119/168`, `stranded_reservation.go:192`.
- TIMED OUT (not counted): `slot_plan_watch.go:88`, `wes_edge_watch.go:133` (loop counters turned into endless loops;
  under CI's `ulimit -v` they end as KILLED).
