# Property-based and fuzz tests

> Fleet rule: `.claude/rules/fleet/property-and-fuzz-testing.md`. Run: `make prop` (rapid, 1000 checks), `make fuzz-smoke` (every `Fuzz*`, 10s each).

## Fuzz targets (Go native fuzzing)

| Target | Package | Contract |
|---|---|---|
| `FuzzListOpenExceptionsArguments` | `internal/adapters/inbound/mcp` | FuzzListOpenExceptionsArguments: arbitrary JSON offered as the arguments of list_open_exceptions never panics the server, and the call only succeeds when the arguments are an object whose severity is absent, null, empty or one of  |
| `FuzzDecodeActBody` | `internal/adapters/inbound/http` | FuzzDecodeActBody: the act routes' body decoder never panics and answers exactly one of continue, 400, 413 or 415. It continues only for an application/json media type, one complete JSON value no larger than the limit (trailing da |
| `FuzzValidIdempotencyKey` | `internal/adapters/inbound/http` | FuzzValidIdempotencyKey: the key rule is exactly "1-128 printable ASCII, first and last visible" (the fleet REST guideline pattern), checked against an independent regular expression. |
| `FuzzReadIdempotencyKey` | `internal/adapters/inbound/http` | FuzzReadIdempotencyKey: whatever header values arrive, the act middleware's reader never panics and continues only for exactly one valid value, which it returns unchanged; otherwise it answers 400. |
| `FuzzAssistantTurn` | `internal/adapters/outbound/llm/anthropic` | FuzzAssistantTurn: whatever the model says (any JSON as a Messages API response), processing one assistant turn never panics and the model's only actuators hold: the invoker is only ever called for the one offered read tool, never |
| `FuzzToolArgsAgainstSchema` | `internal/adapters/outbound/llm/anthropic` | FuzzToolArgsAgainstSchema: for any arguments the model sends, the schema gate never panics and what it lets through really satisfies the schema (required key present, enum member, integer in range, nothing extra), and the independ |
| `FuzzScreenRationale` | `internal/adapters/outbound/llm/anthropic` | FuzzScreenRationale: the echo screen never panics, and what it passes contains none of the injection markers and none of the system prompt's substantial lines (after the same case and whitespace folding). |
| `FuzzReleaseNextWorkAnswer` | `internal/adapters/outbound/a2a` | FuzzReleaseNextWorkAnswer: whatever a peer answers to release_next_work, the client never panics and returns either the released unit or exactly one of the port's three typed errors: a problem maps by status (404 unknown path, 409 |
| `FuzzAssignLaborAnswer` | `internal/adapters/outbound/a2a` | FuzzAssignLaborAnswer: the assign_labor delegation answer maps like the release one (404 not found, 409 rejected, 400 invalid, anything else unreachable) and success only ever comes from a laborAssigned object. |
| `FuzzRescheduleAnswer` | `internal/adapters/outbound/a2a` | FuzzRescheduleAnswer: the dock-scheduling answer is accepted only when it is the reschedule of THIS appointment, attributed to THIS proposal and approver (a write guard: an answer that does not echo the attribution is off-contract |
| `FuzzOpenExceptionsAnswer` | `internal/adapters/outbound/a2a` | FuzzOpenExceptionsAnswer: the advisory exception lookup never panics; it answers an ExceptionSummary or a wrapped ErrExceptionContextUnavailable, never both, and a summary is always consistent (see assertSummary). |
| `FuzzValidatePlan` | `internal/domain/policy` | FuzzValidatePlan: the guard on the model's submit_plan answer never panics, answers nil or ErrInvalidPlan, accepts only a plan inside the closed action set with in-range heads and a bounded non-empty rationale, and Arbitrate never |
| `FuzzParseLLMMode` | `internal/domain/policy` | FuzzParseLLMMode: any string is one of the three modes (or empty = off) or an error, never a silent default. |
| `FuzzVerifyArbitraryToken` | `internal/domain/approval` | FuzzVerifyArbitraryToken: any string offered as a confirmation token never panics and is never accepted by any of the three verifiers (it carries no valid signature), and the refusal is a documented sentinel. |
| `FuzzVerifySignedPayload` | `internal/domain/approval` | FuzzVerifySignedPayload: a payload that carries a VALID signature but arbitrary content exercises the positional decoder and the per-kind checks: no verifier panics, each accepted result satisfies the invariants of its kind, and o |
| `FuzzUnpackSlot` | `internal/domain/approval` | FuzzUnpackSlot: any string either fails to unpack or yields a forward window and a canonical non-negative version, and packing what was unpacked unpacks to the same slot (pack and unpack agree). |

## Properties (pgregory.net/rapid)

| Test | Package | Property |
|---|---|---|
| `TestOpenExceptionsAreCorrelatedRankedAndFilteredProp` | `internal/adapters/inbound/mcp` | TestOpenExceptionsAreCorrelatedRankedAndFilteredProp: for any readings of up to five paths, a path is an open exception exactly when at least two independent signals fire (critical at three, else warning); the list is ranked criti |
| `TestActBodyRoundTripAndTrailingDataProp` | `internal/adapters/inbound/http` | TestActBodyRoundTripAndTrailingDataProp: any token string survives the act body decoder, and the same body followed by anything but whitespace (a second value, a stray closing bracket or brace, garbage) is a 400. |
| `TestFingerprintSeparatesRequestsProp` | `internal/adapters/inbound/http` | TestFingerprintSeparatesRequestsProp: the idempotency fingerprint is deterministic and two requests share it exactly when method, path and body all match. |
| `TestScreenRationaleCatchesEchoesInAnyDisguiseProp` | `internal/adapters/outbound/llm/anthropic` | TestScreenRationaleCatchesEchoesInAnyDisguiseProp: a rationale that embeds an injection marker or a whole system prompt line is refused however it is cased and spaced, and a plain rationale built from neither is accepted. |
| `TestBoundedToolNameIsLogSafeProp` | `internal/adapters/outbound/llm/anthropic` | TestBoundedToolNameIsLogSafeProp: a model-chosen tool name is cut to 64 runes and loses CR and LF before it reaches a log line or a recorded call. |
| `TestReleaseWorkConfirmationGateProp` | `internal/application/usecases` | TestReleaseWorkConfirmationGateProp: random proposals, approvals, forged tokens and clock moves keep the act slice equal to its model: a token is minted only for a complete release_next_work recommendation, the delegation runs at  |
| `TestConcurrentApprovalsOfOneTokenDelegateOnceProp` | `internal/application/usecases` | TestConcurrentApprovalsOfOneTokenDelegateOnceProp: however many callers redeem the same token at once, exactly one delegation happens and everyone else is told the token is used. |
| `TestEnvelopeDelegationChainProp` | `internal/domain/controlenvelope` | TestEnvelopeDelegationChainProp: random delegations, tool calls, repeat-guard records and clock reads keep every envelope of the chain equal to its model: at most two hops, each hop spends its own budget (a delegation does not tou |
| `TestRepeatKeyIdentifiesTheCallProp` | `internal/domain/controlenvelope` | TestRepeatKeyIdentifiesTheCallProp: the repeat guard's key is deterministic, and two calls share a key exactly when peer, skill and arguments are all equal; the key always names the peer and the skill. |
| `TestFromContextCarriesTheEnvelopeOrStartsAFreshRootProp` | `internal/domain/controlenvelope` | TestFromContextCarriesTheEnvelopeOrStartsAFreshRootProp: a carried envelope comes back as itself, otherwise a root goal with the policy defaults and a fresh goal- id. |
| `TestValidatePlanAcceptsExactlyTheLegalPlansProp` | `internal/domain/policy` | TestValidatePlanAcceptsExactlyTheLegalPlansProp: the guard on the LLM's submit_plan answer accepts a plan exactly when its action is in the closed set, heads are 1..50 for assign_labor and 0 otherwise, and the rationale is 1..1000 |
| `TestArbitrateNeverLetsAnInvalidPlanActProp` | `internal/domain/policy` | TestArbitrateNeverLetsAnInvalidPlanActProp: only mode on with a valid plan changes the decision, and then exactly its action, heads and rationale; every other combination (off, shadow, an error, no plan, an invalid plan) keeps the |
| `TestParseLLMModeIsClosedProp` | `internal/domain/policy` | TestParseLLMModeIsClosedProp: the three modes round-trip, the empty string is off, and every other string is an error that names the offending value (never a silent fallback to off). |
| `TestDecideOnlyActsOnCompleteEvidenceProp` | `internal/domain/policy` | TestDecideOnlyActsOnCompleteEvidenceProp: whatever subset of the three signals is available, the decision is in the closed action set and the two levers are never pulled on a guess: release_next_work needs all three signals, a hea |
| `TestParseRebalanceActionIsClosedProp` | `internal/domain/policy` | TestParseRebalanceActionIsClosedProp: exactly the three upstream actions parse; everything else is an error and yields no action (never a default). |
| `TestLaborReallocationProposalsRespectTheSurplusRulesProp` | `internal/domain/policy` | TestLaborReallocationProposalsRespectTheSurplusRulesProp: for any gap, origin readings and candidate list the ranked moves obey the documented rules: none unless the target is reported understaffed and short; at most min(shortfall |
| `TestReleaseTokenRoundTripAndExpiryProp` | `internal/domain/approval` | TestReleaseTokenRoundTripAndExpiryProp: for any proposal text, Mint then Verify gives back exactly the proposal Mint showed the human; the token is live strictly before ExpiresAt (half-open) and ErrExpired from that instant on, ne |
| `TestMintRefusesWhatIsNotActEnabledProp` | `internal/domain/approval` | TestMintRefusesWhatIsNotActEnabledProp: only release_next_work is act-enabled; every other action, and a blank path, is refused at mint time and yields no token. |
| `TestATamperedOrForeignTokenNeverVerifiesProp` | `internal/domain/approval` | TestATamperedOrForeignTokenNeverVerifiesProp: changing any one byte, truncating, extending, or signing with another key makes every verifier answer ErrInvalidToken (never success, never ErrExpired). |
| `TestTokenKindsAreNotInterchangeableProp` | `internal/domain/approval` | TestTokenKindsAreNotInterchangeableProp: a token of one kind is never redeemable as another kind. |
| `TestReallocationAndRescheduleRoundTripProp` | `internal/domain/approval` | TestReallocationAndRescheduleRoundTripProp: both token kinds give back exactly what was minted. Windows are drawn with sub-second precision; Observation O2 (PBT.md) skips the one case where truncation to whole seconds empties the  |
| `TestRescheduleMintRefusesAnInvalidWindowProp` | `internal/domain/approval` | TestRescheduleMintRefusesAnInvalidWindowProp: blank ids, a zero start, a window that is not forward and a negative version are refused with ErrInvalidToken and no token. |
| `TestOversizeTokensAreRefusedNeverMisreadProp` | `internal/domain/approval` | TestOversizeTokensAreRefusedNeverMisreadProp: Verify bounds untrusted input at 4096 characters, so a token longer than that (Observation O1: Mint does not bound the rationale) is ErrInvalidToken, and a shorter one verifies. |
| `TestSignerConstructionRefusesWeakKeysAndSillyTTLsProp` | `internal/domain/approval` | TestSignerConstructionRefusesWeakKeysAndSillyTTLsProp: NewSigner never defaults silently. |
| `TestSignerTokenLifecycleModelProp` (+ `...Coverage`) | `internal/domain/approval` | Model-based: random mints of all three token kinds (incl. refused ones), verifications by every verifier, forgeries and clock moves (onto and just before each expiry) keep the Signer equal to its model; a minted token gives back exactly what was minted to its own verifier, ErrInvalidToken to the other two, ErrExpired from its whole-second expiry on; verification never consumes. |
| `TestTokenLengthBoundaryIsInclusiveProp` | `internal/domain/approval` | A genuine token of exactly 4096 characters verifies; the next possible length (4098) is refused unread. |
| `TestEnvelopeDelegationChainPropCoverage` | `internal/domain/controlenvelope` | Generator coverage of the (upgraded) envelope model: both hops, the hop limit, a spent and an over-spent budget, a repeat-guard hit, both sides of the deadline. |
| `TestValidIsExactlyTheFourLevelsProp` | `internal/domain/authority` | Valid is the closed set L1..L4. |
| `TestGraphMatchesItsLinearScanOracleProp` | `internal/domain/capabilitygraph` | New, Resolve, CheckReasonerAllowList and StalePending agree with linear-scan reference oracles over random route tables. |
| `TestCorrelateUtilizationMatchesTheDecisionTableProp` | `internal/domain/policy` | CorrelateUtilization equals the ADR 0008 decision table (on and around every threshold) and its rationale quotes the right numbers. |
| `TestCorrelateUtilizationNeedsAnObservationProp` | `internal/domain/policy` | No signal, or nothing observed, correlates nothing. |
| `TestServiceSignalSeverityIsTheWorstOfItsSignalsProp` | `internal/domain/policy` | A service's severity is the worst of its signals, raised to warning by any error log line. |
| `TestActSlicesModelProp` (+ `...Coverage`) | `internal/application/usecases` | Model-based: the three act slices over one signer and clock; every refusal in documented order, exactly one delegation with exactly the bound request per accepted approval (at-most-once even when the peer fails), no cross-slice redemption. |
| `TestIdempotentActSliceModelProp` (+ `...Coverage`) | `internal/adapters/inbound/http` | Model-based: the release act slice behind the real router, Idempotency-Key middleware and memory key store; stored answers replay byte for byte with no delegation, released ones re-run, reused keys are 409, retention expiry re-runs. |

## Model-based coverage

Wave 2 (fleet standard section 1): every package under `internal/domain/` and the application layer, by class.
This agent owns no aggregate and no persisted state (ADR 0001), so class A here means the stateful objects it
does have: the confirmation-token signer, the control envelope and the act slices' single-use nonce sets.

| Package | Class | Why | Model / properties |
|---|---|---|---|
| `internal/domain/approval` | A | `Signer`: Mint/MintReallocation/MintReschedule and three verifiers over a clock; a token goes live -> expired, kinds must never mix. No Snapshot/Restore: the token is the snapshot, and the model asserts its round trip on every step. | `TestSignerTokenLifecycleModelProp` + `...Coverage` (new); wave-1 round-trip/tamper/kind properties kept |
| `internal/domain/controlenvelope` | A | `Envelope`: ForDelegation (hop limit), AdmitToolCall (budget), Record/Seen (repeat guard), Remaining/Expired. | `TestEnvelopeDelegationChainProp` upgraded: coverage twin, `admit` spends up to budget+2 calls per step so the edge is reached at 100 checks, a `seen` observe action, the exact deadline instant drawn explicitly, an Expired oracle that no longer restates the code |
| `internal/domain/authority` | B | Constants plus one closed-set predicate (gremlins finds no mutant in it). | `TestValidIsExactlyTheFourLevelsProp` |
| `internal/domain/capabilitygraph` | B | Validated, immutable routing table (value object). | `TestGraphMatchesItsLinearScanOracleProp` (reference oracle) |
| `internal/domain/policy` | B | Pure decision policies, no state. | wave-1 properties (Decide, ValidatePlan/Arbitrate, ParseLLMMode, ParseRebalanceAction, labor reallocation) + `TestCorrelateUtilization*Prop`, `TestServiceSignalSeverity*Prop`; the remaining read-model summaries (daily brief, inbound/capacity outlook, transfer triage, yard-dock brief, slot-plan and WES-edge watches, master-data gaps, travel factor, stranded reservation, reschedule slot) keep their example tests |
| `internal/application/usecases` (act slices) | A (application layer) | ReleaseWork, LaborReallocation, AppointmentReschedule: propose -> approve with a process-local single-use nonce set each. | `TestActSlicesModelProp` + `...Coverage` (new, all three slices); wave-1 `TestReleaseWorkConfirmationGateProp` kept (its outcomes are now also covered, with a coverage twin, by the three-slice model) and `TestConcurrentApprovalsOfOneTokenDelegateOnceProp` |
| `internal/adapters/inbound/http` (act Idempotency-Key) | application layer | The Idempotency-Key guard (ADR 0030/0033) lives in the inbound adapter, so the replay model drives the real router. | `TestIdempotentActSliceModelProp` + `...Coverage` (new) |
| other `internal/application/usecases` | E | Read-only compositions of MCP/REST reads into the policy functions above; no state, no write. | example tests + BDD |
| class C (projections) | none | No Kafka I/O, no read model of its own (CloudEvents are not consumed or published here). | n/a |
| class D (decoders) | D | Act body, Idempotency-Key, MCP arguments, A2A answers, LLM turns, token payloads. | wave-1 fuzz targets (table above) |

There are no CloudEvents in this service, so the application-layer model checks the write ports instead: the exact
delegation requests each peer received, in order, field for field.

Every new property was checked against a hand mutation (`go test -overlay`, the worktree untouched) and failed
and shrank on each: token expiry boundary, the reschedule kind check (needs a rationale that reads as a packed
slot), the reallocation target guard, window truncation, the 4096-character bound, the tool budget, the deadline,
the proposal-id check, the nonce consume, the reschedule idempotency key, the approver guard, OUTCOME storage,
the replay header, the key retention, the utilization thresholds and idle-share guard, the error-log severity
bump, MCP-only indexing, stale pending, and the authority closed set (21 mutants, 21 killed).

Coverage twins run at rapid's default 100 checks (gremlins runs without `-rapid.checks`) and were run 200-300
times each without a miss. `TestActSlicesModelPropCoverage` pools three `rapid.Check` runs (an outcome such as a
reschedule replay needs a proposal, an approval and a second approval of the same slice).

## Not covered, and why

- The policy read-model summaries listed as example-tested in "Model-based coverage" have no property yet.
- This service has no Kafka consumer and no aggregate of its own; there is nothing to replay.
- Projector replay and database-backed behaviour: integration tests (testcontainers) cover them.

## Findings

- O1 (observation): approval.Signer.Mint does not bound the rationale/source length, but Verify refuses tokens over 4096 characters, so a proposal with a very long rationale mints a token that can never be redeemed (fails safe: ErrInvalidToken). Not changed; pinned by TestOversizeTokensAreRefusedNeverMisreadProp.
- O2 (observation): MintReschedule accepts a window whose whole-second truncation is empty (sub-second window), and a window beyond year 9999; the token then fails VerifyReschedule. Fails safe; not changed (the round-trip property skips the empty case and stays under year 9999).
- O4 (observation): capabilitygraph indexes MCP routes by the joined key `context + "/" + name`, so routes (`a/b`, `c`) and (`a`, `b/c`) collide (New calls them duplicates, Resolve(`a`, `b/c`) answers the first). Unreachable with fleet context names (no slash), so not changed; the oracle property draws slash-free names.
- O5 (observation, application view of O2): a reschedule proposal whose window is under one second once cut to whole seconds is minted and shown but every approval is ErrInvalidToken. The policy proposes whole-minute slots, so it is unreachable today; TestActSlicesModelProp predicts it rather than skipping it.
- O6 (wave 2): no bug found by the model tests. The one gremlins survivor in approval (`len(token) > maxTokenLen` boundary) is now killed by TestTokenLengthBoundaryIsInclusiveProp.
- F1 (wave 2, test harness, fixed): the four a2a answer fuzz targets shared ONE client across inputs, so after three consecutive failing inputs the peer circuit breaker opened and the next input (a 404 problem) came back as "breaker open"; `make fuzz-smoke FUZZTIME=5s` failed locally on FuzzReleaseNextWorkAnswer. Each input now gets a fresh client; the bogus crasher was not kept (it came from the shared breaker, not from the input).
- F2 (nightly fuzz, oracle fixed, code unchanged): the nightly of 2026-12-19 ran on the commit before F1 and failed FuzzReleaseNextWorkAnswer, FuzzAssignLaborAnswer and FuzzRescheduleAnswer with "peer circuit breaker open" (the F1 shared-client artefact; the three inputs pass with a fresh client per input and are kept as seeds). A 2m run on develop then found a different crash: a peer answer whose `data` is valid JSON with a number outside the float64 range (`1e1000`) next to a problem. The A2A SDK decodes data parts into `map[string]any`, so it refuses the WHOLE message ("result violates A2A spec") and the client returns the port's unreachable error: the documented off-contract outcome. The oracle wrongly still expected the problem's status mapping (and its detail in the error), which the client can never see. The oracle now checks such answers (`sdkDecodable`) for exactly the unreachable error and the zero value, in all three mapping targets; seed `testdata/fuzz/FuzzReleaseNextWorkAnswer/fdf3a0414ef5b02e` plus a `{"x":1e1000}` + 409 seed in fuzzSeeds.
- O3: no bugs found: every fuzz target and property ran clean; mutation checks (token expiry, hop limit, plan heads guard, partial-evidence guard, token replay guard) were each caught by a property.
