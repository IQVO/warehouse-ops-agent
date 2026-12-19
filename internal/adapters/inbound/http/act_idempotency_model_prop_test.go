package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"

	inboundhttp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/http"
	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/memory"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The release act slice behind the real router, the real Idempotency-Key middleware and the
// in-memory key store cmd/agent wires, as a state machine (STANDARD section 2.8). The model
// keeps, per key, the fingerprint (method, path, body) and the answer it stored; per token,
// whether it was spent and when it expires; and the number of delegations. It decides from
// its own replay table (2xx stored; 400/410 and token-used/no-pending-work 409 stored; 409
// not-recommended/incomplete-evidence and every 5xx released, ADR 0030/0033) what each
// request must answer, whether it is a replay, and whether wes-work-planning was called.

const (
	ikStoreTTL = 10 * time.Minute
	ikTokenTTL = 5 * time.Minute
)

// ikDecider answers the decision (or error) the harness set for the next request.
type ikDecider struct {
	d   policy.Decision
	err error
}

func (f *ikDecider) Execute(_ context.Context, _, _, pathId string) (policy.Decision, error) {
	d := f.d
	d.PathId = pathId
	return d, f.err
}

// ikReleaser counts delegations and answers the error the harness set.
type ikReleaser struct {
	calls atomic.Int32
	err   error
}

func (f *ikReleaser) ReleaseNextWork(_ context.Context, pathId string) (ports.ReleasedWork, error) {
	f.calls.Add(1)
	if f.err != nil {
		return ports.ReleasedWork{}, f.err
	}
	return ports.ReleasedWork{WorkUnitId: "wu-" + pathId, CPT: "2026-12-24T09:00:00Z", Ref: "order-" + pathId}, nil
}

// ikStored is the model of one stored answer.
type ikStored struct {
	fingerprint string
	status      int
	body        []byte
	at          time.Time
}

// ikToken is the model of one minted token.
type ikToken struct {
	token string
	exp   time.Time
	used  bool
}

// ikRequest is one request as sent: enough to send it again.
type ikRequest struct {
	path, key, body string
}

type ikHarness struct {
	cov      *modelCoverage
	clock    time.Time
	router   http.Handler
	decider  *ikDecider
	releaser *ikReleaser

	keySeq    int
	stored    map[string]*ikStored
	tokens    []*ikToken
	delegated int
	last      *ikRequest
}

func newIkHarness(t *rapid.T, cov *modelCoverage) *ikHarness {
	h := &ikHarness{cov: cov, clock: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), decider: &ikDecider{}, releaser: &ikReleaser{}, stored: map[string]*ikStored{}}
	clock := func() time.Time { return h.clock }
	signer, err := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), ikTokenTTL, clock)
	if err != nil {
		t.Fatal(err)
	}
	uc, err := usecases.NewReleaseWork(h.decider, signer, h.releaser, nil, clock)
	if err != nil {
		t.Fatal(err)
	}
	store, err := memory.NewIdempotencyStore(ikStoreTTL, 4096, clock)
	if err != nil {
		t.Fatal(err)
	}
	h.router = inboundhttp.NewRouter(&inboundhttp.Handlers{DailyBrief: newTestDailyBrief(), ReleaseWork: uc, Idempotency: store}, "warehouse-ops-agent-test")
	return h
}

func (h *ikHarness) newKey() string {
	h.keySeq++
	return fmt.Sprintf("ik-key-%d", h.keySeq)
}

func (h *ikHarness) send(r ikRequest) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, r.path, strings.NewReader(r.body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", r.key)
	rec := httptest.NewRecorder()
	h.router.ServeHTTP(rec, req)
	h.last = &r
	return rec
}

// live is the stored answer for key that still replays now, if any.
func (h *ikHarness) live(key string) *ikStored {
	s, ok := h.stored[key]
	if !ok || h.clock.Sub(s.at) >= ikStoreTTL {
		return nil
	}
	return s
}

// ikOutcome is what the model predicts a fresh execution answers.
type ikOutcome struct {
	status   int
	stored   bool
	label    string
	newToken bool
}

// arrangePropose sets the decider for the next propose and predicts its answer.
func (h *ikHarness) arrangePropose(t *rapid.T) ikOutcome {
	h.decider.d = policy.Decision{RecommendedAction: policy.ActionReleaseNextWork, Rationale: "backlog over wip", Source: policy.SourceDeterministic}
	h.decider.err = nil
	switch rapid.IntRange(0, 5).Draw(t, "decision") {
	case 0:
		h.decider.d.RecommendedAction = policy.FlowBalanceActionHold
		return ikOutcome{status: http.StatusConflict, label: "propose 409 not recommended"}
	case 1:
		h.decider.d.Partial, h.decider.d.MissingSignals = true, []string{"workforce-management"}
		return ikOutcome{status: http.StatusConflict, label: "propose 409 incomplete evidence"}
	case 2:
		h.decider.err = usecases.ErrInvalidInput
		return ikOutcome{status: http.StatusBadRequest, stored: true, label: "propose 400"}
	case 3:
		h.decider.err = ports.ErrWorkPlanningUnreachable
		return ikOutcome{status: http.StatusBadGateway, label: "propose 502"}
	}
	return ikOutcome{status: http.StatusOK, stored: true, label: "propose 200", newToken: true}
}

// arrangeApprove sets the releaser for the next approve of body and predicts its answer,
// spending the token in the model when the approval passes the gate.
func (h *ikHarness) arrangeApprove(t *rapid.T, tok *ikToken) ikOutcome {
	h.releaser.err = nil
	peer := rapid.IntRange(0, 4).Draw(t, "peer")
	switch peer {
	case 0:
		h.releaser.err = ports.ErrNoPendingWork
	case 1:
		h.releaser.err = ports.ErrWorkPlanningUnreachable
	}
	switch {
	case tok == nil:
		return ikOutcome{status: http.StatusBadRequest, stored: true, label: "approve 400 invalid token"}
	case !h.clock.Before(tok.exp):
		return ikOutcome{status: http.StatusGone, stored: true, label: "approve 410 expired"}
	case tok.used:
		return ikOutcome{status: http.StatusConflict, stored: true, label: "approve 409 token used"}
	}
	tok.used = true
	h.delegated++
	switch peer {
	case 0:
		return ikOutcome{status: http.StatusConflict, stored: true, label: "approve 409 no pending work"}
	case 1:
		return ikOutcome{status: http.StatusBadGateway, label: "approve 502"}
	}
	return ikOutcome{status: http.StatusOK, stored: true, label: "approve 200"}
}

// expectFresh sends r, which the model says executes, and checks the answer against want.
func (h *ikHarness) expectFresh(t *rapid.T, r ikRequest, want ikOutcome) {
	rec := h.send(r)
	if rec.Code != want.status || rec.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("%s %s (key %s): %d replayed=%q %s, want a fresh %d (%s)", r.path, r.body, r.key, rec.Code, rec.Header().Get("Idempotency-Replayed"), rec.Body, want.status, want.label)
	}
	if want.newToken {
		var out struct {
			Token     string `json:"token"`
			ExpiresAt string `json:"expiresAt"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
			t.Fatalf("propose 200 without a token: %s", rec.Body)
		}
		exp := h.clock.UTC().Add(ikTokenTTL).Truncate(time.Second)
		if out.ExpiresAt != exp.Format(time.RFC3339) {
			t.Fatalf("token expires at %s, model %s", out.ExpiresAt, exp.Format(time.RFC3339))
		}
		h.tokens = append(h.tokens, &ikToken{token: out.Token, exp: exp})
	}
	if want.stored {
		h.stored[r.key] = &ikStored{fingerprint: r.path + "\n" + r.body, status: rec.Code, body: rec.Body.Bytes(), at: h.clock}
	} else {
		delete(h.stored, r.key)
	}
	h.cov.reach(want.label)
}

// run sends r: a replay when the model holds a live answer for the key, a 409 when the key
// holds a live answer for another request, otherwise a fresh execution predicted by arrange.
func (h *ikHarness) run(t *rapid.T, r ikRequest, arrange func() ikOutcome) {
	s := h.live(r.key)
	switch {
	case s != nil && s.fingerprint == r.path+"\n"+r.body:
		before := h.releaser.calls.Load()
		rec := h.send(r)
		if rec.Code != s.status || !bytes.Equal(rec.Body.Bytes(), s.body) || rec.Header().Get("Idempotency-Replayed") != "true" || h.releaser.calls.Load() != before {
			t.Fatalf("replay of %s (key %s) = %d %q replayed=%q, want the stored %d %q and no delegation", r.path, r.key, rec.Code, rec.Body, rec.Header().Get("Idempotency-Replayed"), s.status, s.body)
		}
		h.cov.reach("replayed")
	case s != nil:
		rec := h.send(r)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "idempotency-key-reused") {
			t.Fatalf("key %s reused for %s %s = %d %s, want 409 idempotency-key-reused", r.key, r.path, r.body, rec.Code, rec.Body)
		}
		h.cov.reach("key reused")
	default:
		if _, held := h.stored[r.key]; held {
			h.cov.reach("stored answer expired")
		}
		h.expectFresh(t, r, arrange())
	}
}

func (h *ikHarness) proposeBody(t *rapid.T) string {
	path := rapid.SampledFrom([]string{"pick-a", "pick-b"}).Draw(t, "path")
	return `{"pathId":"` + path + `","buildingId":"b1","shiftId":"s1"}`
}

func (h *ikHarness) approveBody(t *rapid.T) (string, *ikToken) {
	if len(h.tokens) == 0 || rapid.IntRange(0, 7).Draw(t, "junkToken") == 0 {
		return `{"token":"not-a-token"}`, nil
	}
	tok := h.tokens[rapid.IntRange(0, len(h.tokens)-1).Draw(t, "token")]
	return `{"token":"` + tok.token + `"}`, tok
}

func (h *ikHarness) propose(t *rapid.T) {
	h.run(t, ikRequest{path: proposalsPath, key: h.newKey(), body: h.proposeBody(t)}, func() ikOutcome { return h.arrangePropose(t) })
}

func (h *ikHarness) approve(t *rapid.T) {
	body, tok := h.approveBody(t)
	h.run(t, ikRequest{path: approvalsPath, key: h.newKey(), body: body}, func() ikOutcome { return h.arrangeApprove(t, tok) })
}

// tokenOf is the model token a request body names, if any.
func (h *ikHarness) tokenOf(body string) *ikToken {
	for _, tok := range h.tokens {
		if strings.Contains(body, `"`+tok.token+`"`) {
			return tok
		}
	}
	return nil
}

// retry re-sends the previous request with the same key and body, as a client does after a
// timeout: a stored answer replays, a released one runs again.
func (h *ikHarness) retry(t *rapid.T) {
	if h.last == nil {
		return
	}
	r := *h.last
	if r.path == proposalsPath {
		h.run(t, r, func() ikOutcome { return h.arrangePropose(t) })
		return
	}
	h.run(t, r, func() ikOutcome { return h.arrangeApprove(t, h.tokenOf(r.body)) })
}

// reuse sends a different request under the previous key.
func (h *ikHarness) reuse(t *rapid.T) {
	if h.last == nil {
		return
	}
	key := h.last.key
	if rapid.Bool().Draw(t, "toPropose") {
		body := h.proposeBody(t)
		if h.last.path == proposalsPath && body == h.last.body {
			body = strings.Replace(body, `"shiftId":"s1"`, `"shiftId":"s2"`, 1)
		}
		h.run(t, ikRequest{path: proposalsPath, key: key, body: body}, func() ikOutcome { return h.arrangePropose(t) })
		return
	}
	body, tok := h.approveBody(t)
	if h.last.path == approvalsPath && body == h.last.body {
		body = `{"token":"another-junk-token"}`
		tok = nil
	}
	h.run(t, ikRequest{path: approvalsPath, key: key, body: body}, func() ikOutcome { return h.arrangeApprove(t, tok) })
}

// advance moves the clock a little, past the token lifetime, or past the key retention.
func (h *ikHarness) advance(t *rapid.T) {
	switch rapid.IntRange(0, 5).Draw(t, "jump") {
	case 0:
		h.clock = h.clock.Add(ikTokenTTL)
	case 1:
		h.clock = h.clock.Add(ikStoreTTL)
	default:
		h.clock = h.clock.Add(time.Duration(rapid.Int64Range(1, 60).Draw(t, "seconds")) * time.Second)
	}
}

// check: wes-work-planning was called exactly as often as the model let an approval through.
func (h *ikHarness) check(t *rapid.T) {
	if got := int(h.releaser.calls.Load()); got != h.delegated {
		t.Fatalf("%d delegations, model %d", got, h.delegated)
	}
}

// ikQuiet discards the request log for the rest of the test: thousands of requests per run.
func ikQuiet(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
}

func runIdempotentActModel(t *rapid.T, cov *modelCoverage) {
	h := newIkHarness(t, cov)
	cov.repeat(t, map[string]func(*rapid.T){
		"propose": h.propose, "approve": h.approve, "retry": h.retry, "reuse": h.reuse, "advance": h.advance,
	}, h.check)
}

// TestIdempotentActSliceModelProp: random proposals, approvals, retries under the same key,
// key reuse with another body and clock moves keep the router equal to its model: a stored
// answer (2xx, a FINAL or OUTCOME refusal) replays byte for byte with Idempotency-Replayed:
// true and calls nobody; a released one (RETRYABLE 409, any 5xx) runs again, so a retried
// approval whose delegation failed meets its spent token (409, at-most-once); a key bound to
// another request is 409 idempotency-key-reused; a stored answer stops replaying once the
// retention passes; and wes-work-planning is called exactly once per approval that passed
// the confirmation gate.
func TestIdempotentActSliceModelProp(t *testing.T) {
	ikQuiet(t)
	rapid.Check(t, func(t *rapid.T) { runIdempotentActModel(t, nil) })
}

// TestIdempotentActSliceModelPropCoverage: at rapid's default 100 checks the generator
// reaches every answer of both routes, a replay, a reused key and an expired stored answer.
func TestIdempotentActSliceModelPropCoverage(t *testing.T) {
	ikQuiet(t)
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runIdempotentActModel(t, cov) })
	states := []string{"propose 200", "propose 409 not recommended", "propose 409 incomplete evidence", "propose 400", "propose 502",
		"approve 200", "approve 409 no pending work", "approve 409 token used", "approve 410 expired", "approve 400 invalid token", "approve 502",
		"replayed", "key reused", "stored answer expired"}
	sort.Strings(states)
	cov.require(t, states...)
}
