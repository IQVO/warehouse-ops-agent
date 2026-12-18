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

## Not covered, and why

- Aggregates and consumers not listed above have example and BDD tests only; they are the next targets.
- Projector replay and database-backed behaviour: integration tests (testcontainers) cover them.

## Findings

- O1 (observation): approval.Signer.Mint does not bound the rationale/source length, but Verify refuses tokens over 4096 characters, so a proposal with a very long rationale mints a token that can never be redeemed (fails safe: ErrInvalidToken). Not changed; pinned by TestOversizeTokensAreRefusedNeverMisreadProp.
- O2 (observation): MintReschedule accepts a window whose whole-second truncation is empty (sub-second window), and a window beyond year 9999; the token then fails VerifyReschedule. Fails safe; not changed (the round-trip property skips the empty case and stays under year 9999).
- O3: no bugs found: every fuzz target and property ran clean; mutation checks (token expiry, hop limit, plan heads guard, partial-evidence guard, token replay guard) were each caught by a property.
