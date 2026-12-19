package usecases_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

var errPropUpstream = errors.New("prop: upstream down")

// propDecider answers whatever decision the harness set.
type propDecider struct {
	d   policy.Decision
	err error
}

func (f *propDecider) Execute(_ context.Context, _, _, pathId string) (policy.Decision, error) {
	d := f.d
	d.PathId = pathId
	return d, f.err
}

// propReleaser counts delegations per path and fails on demand.
type propReleaser struct {
	calls atomic.Int32
	mu    sync.Mutex
	paths []string
	err   error
}

func (f *propReleaser) ReleaseNextWork(_ context.Context, pathId string) (ports.ReleasedWork, error) {
	f.calls.Add(1)
	f.mu.Lock()
	f.paths = append(f.paths, pathId)
	err := f.err
	f.mu.Unlock()
	if err != nil {
		return ports.ReleasedWork{}, err
	}
	return ports.ReleasedWork{WorkUnitId: "wu-" + pathId, Ref: "ref"}, nil
}

// propToken is the model of one minted confirmation token.
type propToken struct {
	token    string
	path     string
	expires  time.Time
	attempts int // approvals that passed verification and consumed the token
}

// releaseHarness drives the propose -> approve flow against its model: the human-confirmation guard of the
// act slice.
type releaseHarness struct {
	clock    time.Time
	uc       *usecases.ReleaseWork
	dec      *propDecider
	rel      *propReleaser
	tokens   []*propToken
	delegate int // model of ReleaseNextWork calls
}

func newReleaseHarness(t *rapid.T) *releaseHarness {
	h := &releaseHarness{clock: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), dec: &propDecider{}, rel: &propReleaser{}}
	signer, err := approval.NewSigner([]byte("0123456789abcdef0123456789abcdef"), 5*time.Minute, func() time.Time { return h.clock })
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h.uc, err = usecases.NewReleaseWork(h.dec, signer, h.rel, logger, func() time.Time { return h.clock })
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func (h *releaseHarness) propose(t *rapid.T) {
	action := rapid.SampledFrom([]policy.RecommendedAction{policy.ActionReleaseNextWork, policy.ActionAssignLabor, policy.FlowBalanceActionHold}).Draw(t, "action")
	partial := rapid.Bool().Draw(t, "partial")
	failing := rapid.IntRange(0, 5).Draw(t, "failing") == 0
	h.dec.d = policy.Decision{RecommendedAction: action, Partial: partial, MissingSignals: []string{"fe"}, Rationale: "why", Source: policy.SourceDeterministic}
	h.dec.err = nil
	if failing {
		h.dec.err = errPropUpstream
	}
	path := rapid.SampledFrom([]string{"pick-a", "pick-b", "pack"}).Draw(t, "path")
	p, err := h.uc.Propose(context.Background(), "b1", "s1", path)
	if tok := h.expectProposal(t, p, err, action, partial, failing); tok {
		h.tokens = append(h.tokens, &propToken{token: p.Token, path: path, expires: p.ExpiresAt})
	}
	if h.rel.calls.Load() != int32(h.delegate) {
		t.Fatalf("proposing delegated work: %d calls, model %d", h.rel.calls.Load(), h.delegate)
	}
}

// expectProposal checks one proposal against the model and reports whether a token was minted.
func (h *releaseHarness) expectProposal(t *rapid.T, p usecases.ReleaseProposal, err error, action policy.RecommendedAction, partial, failing bool) bool {
	switch {
	case failing:
		if !errors.Is(err, errPropUpstream) || p.Token != "" {
			t.Fatalf("upstream failure: %+v, %v", p, err)
		}
	case action != policy.ActionReleaseNextWork:
		if !errors.Is(err, usecases.ErrNotRecommended) || p.Token != "" {
			t.Fatalf("%s must not mint a token: %+v, %v", action, p, err)
		}
	case partial:
		if !errors.Is(err, usecases.ErrIncompleteEvidence) || p.Token != "" {
			t.Fatalf("partial evidence must not mint a token: %+v, %v", p, err)
		}
	default:
		if err != nil || p.Token == "" || !p.ExpiresAt.After(h.clock) {
			t.Fatalf("a complete release recommendation must mint a token: %+v, %v", p, err)
		}
		return true
	}
	return false
}

func (h *releaseHarness) approve(t *rapid.T) {
	if len(h.tokens) == 0 {
		return
	}
	tok := h.tokens[rapid.IntRange(0, len(h.tokens)-1).Draw(t, "token")]
	h.rel.mu.Lock()
	h.rel.err = nil
	if rapid.IntRange(0, 3).Draw(t, "failDelegation") == 0 {
		h.rel.err = errPropUpstream
	}
	failing := h.rel.err != nil
	h.rel.mu.Unlock()
	out, err := h.uc.Approve(context.Background(), tok.token)
	switch {
	case !h.clock.Before(tok.expires):
		if !errors.Is(err, approval.ErrExpired) {
			t.Fatalf("expired token: %v", err)
		}
	case tok.attempts > 0:
		if !errors.Is(err, usecases.ErrTokenAlreadyUsed) {
			t.Fatalf("replayed token (%d earlier attempts): %v", tok.attempts, err)
		}
	default:
		tok.attempts++
		h.delegate++
		if failing {
			if !errors.Is(err, errPropUpstream) {
				t.Fatalf("failed delegation: %v", err)
			}
		} else if err != nil || out.PathId != tok.path || out.Released.WorkUnitId != "wu-"+tok.path || !out.ExecutedAt.Equal(h.clock) {
			t.Fatalf("approve = %+v, %v; want the release of %s at %v", out, err, tok.path, h.clock)
		}
	}
}

func (h *releaseHarness) approveForged(t *rapid.T) {
	if len(h.tokens) == 0 {
		return
	}
	tok := h.tokens[rapid.IntRange(0, len(h.tokens)-1).Draw(t, "token")].token
	var forged string
	switch rapid.IntRange(0, 3).Draw(t, "forge") {
	case 0:
		forged = ""
	case 1:
		forged = tok[:len(tok)-1] + string(rune('A'+(int(tok[len(tok)-1])+1)%26))
	case 2:
		forged = "x" + tok
	default:
		forged = tok + "."
	}
	if forged == tok {
		return
	}
	if _, err := h.uc.Approve(context.Background(), forged); err == nil || errors.Is(err, usecases.ErrTokenAlreadyUsed) {
		t.Fatalf("a forged token %q was %v", forged, err)
	}
}

func (h *releaseHarness) advance(t *rapid.T) {
	h.clock = h.clock.Add(time.Duration(rapid.Int64Range(1, 400).Draw(t, "seconds")) * time.Second)
}

func (h *releaseHarness) check(t *rapid.T) {
	if got := int(h.rel.calls.Load()); got != h.delegate {
		t.Fatalf("%d delegations, model %d", got, h.delegate)
	}
	for _, tok := range h.tokens {
		if tok.attempts > 1 {
			t.Fatalf("token for %s was redeemed %d times", tok.path, tok.attempts)
		}
	}
}

// TestReleaseWorkConfirmationGateProp: random proposals, approvals, forged tokens and clock moves keep the act
// slice equal to its model: a token is minted only for a complete release_next_work recommendation, the
// delegation runs at most once per token (a failed delegation still consumes it: at-most-once), never for an
// expired, replayed or forged token, and proposing alone never delegates anything.
func TestReleaseWorkConfirmationGateProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := newReleaseHarness(t)
		t.Repeat(map[string]func(*rapid.T){
			"propose": h.propose, "approve": h.approve, "forged": h.approveForged, "advance": h.advance, "": h.check,
		})
	})
}

// TestConcurrentApprovalsOfOneTokenDelegateOnceProp: however many callers redeem the same token at once,
// exactly one delegation happens and everyone else is told the token is used.
func TestConcurrentApprovalsOfOneTokenDelegateOnceProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		h := newReleaseHarness(t)
		h.dec.d = policy.Decision{RecommendedAction: policy.ActionReleaseNextWork, Rationale: "why", Source: policy.SourceDeterministic}
		p, err := h.uc.Propose(context.Background(), "b1", "s1", "pick-a")
		if err != nil {
			t.Fatal(err)
		}
		n := rapid.IntRange(2, 12).Draw(t, "callers")
		var wg sync.WaitGroup
		var ok, used atomic.Int32
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				switch _, err := h.uc.Approve(context.Background(), p.Token); {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, usecases.ErrTokenAlreadyUsed):
					used.Add(1)
				}
			}()
		}
		wg.Wait()
		if ok.Load() != 1 || used.Load() != int32(n-1) || h.rel.calls.Load() != 1 {
			t.Fatalf("%d callers: %d succeeded, %d told used, %d delegations", n, ok.Load(), used.Load(), h.rel.calls.Load())
		}
	})
}
