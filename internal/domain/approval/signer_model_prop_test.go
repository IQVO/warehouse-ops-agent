package approval

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// The confirmation gate as a state machine (STANDARD section 2): a Signer on a clock the
// test moves mints tokens of three kinds and verifies them, any number of times, until they
// expire. The model is a list of what each mint was asked for plus its own clock: it never
// calls the signer's helpers (no packSlot, no live, no encode) and predicts every return
// value and every error itself.

// sigKind names the three token kinds; it is the model's own enum, not the Action values.
type sigKind int

const (
	kindRelease sigKind = iota
	kindRealloc
	kindResched
)

// sigView is a comparable view of whatever a mint or a verify returned: strings as they
// are, instants as Unix nanoseconds (UTC), so one == compares every field.
type sigView struct {
	A, B, C, D, Nonce string
	Start, End, Exp   int64
	Version           int64
}

// sigToken is the model of one minted token.
type sigToken struct {
	token        string
	kind         sigKind
	want         sigView // what every successful verify of this kind must give back
	exp          time.Time
	unverifiable bool // Observation O2: the window is empty once cut to whole seconds
}

// signerHarness drives one Signer against the model.
type signerHarness struct {
	cov    *modelCoverage
	clock  time.Time
	ttl    time.Duration
	s      *Signer
	other  *Signer // same clock and TTL, another key: its tokens are foreign here
	tokens []*sigToken
	nonces map[string]bool
}

func newSignerHarness(t *rapid.T, cov *modelCoverage) *signerHarness {
	h := &signerHarness{cov: cov, nonces: map[string]bool{}}
	h.clock = propNow.Add(time.Duration(rapid.Int64Range(0, int64(time.Hour)).Draw(t, "start")))
	h.ttl = rapid.OneOf(
		rapid.SampledFrom([]time.Duration{time.Nanosecond, time.Second, 2 * time.Second, 5 * time.Minute, time.Hour}),
		rapid.Map(rapid.Int64Range(1, int64(time.Hour)), func(v int64) time.Duration { return time.Duration(v) }),
	).Draw(t, "ttl")
	h.s = propSigner(t, propKey, h.ttl, &h.clock)
	h.other = propSigner(t, []byte("another-key-another-key-another-key!"), h.ttl, &h.clock)
	return h
}

// expiry is the model's own reading of "ExpiresAt is now + TTL in whole seconds, UTC".
func (h *signerHarness) expiry() time.Time { return h.clock.UTC().Add(h.ttl).Truncate(time.Second) }

func nanos(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UTC().UnixNano()
}

func viewRelease(p Proposal) sigView {
	return sigView{A: string(p.Action), B: p.PathId, C: p.Source, D: p.Rationale, Nonce: p.Nonce, Exp: nanos(p.ExpiresAt)}
}

func viewRealloc(r Reallocation) sigView {
	return sigView{A: r.AssociateId, B: r.FromPathId, C: r.ToPathId, D: r.ProposalId(), Nonce: r.Nonce, Exp: nanos(r.ExpiresAt)}
}

func viewResched(r Reschedule) sigView {
	return sigView{A: r.AppointmentId, B: r.DoorCode, D: r.ProposalId(), Nonce: r.Nonce, Start: nanos(r.WindowStart), End: nanos(r.WindowEnd), Exp: nanos(r.ExpiresAt), Version: r.ExpectedVersion}
}

// minted checks the outcome of a mint the model predicted to succeed (wantErr nil) or to be
// refused with wantErr, and records the new token.
func (h *signerHarness) minted(t *rapid.T, name string, token string, got sigView, err, wantErr error, tok *sigToken) {
	if wantErr != nil {
		if !errors.Is(err, wantErr) || token != "" || got != viewOfNothing(tok.kind) {
			t.Fatalf("%s: want %v and nothing minted, got %q %+v %v", name, wantErr, token, got, err)
		}
		return
	}
	if err != nil || token == "" {
		t.Fatalf("%s: want a token, got %q %v", name, token, err)
	}
	nonce := got.Nonce
	if len(nonce) != 32 || strings.Trim(nonce, "0123456789abcdef") != "" || h.nonces[nonce] {
		t.Fatalf("%s: nonce %q is not 32 fresh lowercase hex digits", name, nonce)
	}
	h.nonces[nonce] = true
	tok.want.Nonce = nonce
	switch tok.kind {
	case kindRealloc:
		tok.want.D = ProposalIdPrefix + nonce
	case kindResched:
		tok.want.D = RescheduleProposalIdPrefix + nonce
	}
	if got != tok.want {
		t.Fatalf("%s: minted %+v, model %+v", name, got, tok.want)
	}
	tok.token = token
	h.tokens = append(h.tokens, tok)
}

func (h *signerHarness) mintRelease(t *rapid.T) {
	action := rapid.SampledFrom([]Action{ActionReleaseNextWork, ActionReleaseNextWork, ActionReallocateLabor, ActionRescheduleAppointment, "assign_labor", ""}).Draw(t, "action")
	path := rapid.SampledFrom([]string{"pick-a", "p", "", " ", "\t\n"}).Draw(t, "path")
	source := rapid.SampledFrom([]string{"deterministic", "llm", "fallback", ""}).Draw(t, "source")
	// A rationale that reads as a packed reschedule slot: only the kind in position 0 then
	// keeps a release token from verifying as a reschedule.
	slot := h.clock.UTC().Truncate(time.Second).Format(time.RFC3339) + "/" + h.clock.UTC().Add(time.Hour).Truncate(time.Second).Format(time.RFC3339) + "#1"
	rationale := rapid.OneOf(rapid.StringN(0, 40, -1), rapid.Just(slot)).Draw(t, "rationale")
	var wantErr error
	switch {
	case action != ActionReleaseNextWork:
		wantErr = ErrUnsupportedAction
		h.cov.reach("refused unsupported action")
	case strings.TrimSpace(path) == "":
		wantErr = ErrInvalidToken
		h.cov.reach("refused blank id")
	}
	exp := h.expiry()
	tok := &sigToken{kind: kindRelease, exp: exp, want: sigView{A: string(ActionReleaseNextWork), B: path, C: source, D: rationale, Exp: exp.UnixNano()}}
	token, p, err := h.s.Mint(action, path, source, rationale)
	h.minted(t, "Mint", token, viewRelease(p), err, wantErr, tok)
}

func (h *signerHarness) mintRealloc(t *rapid.T) {
	associate := rapid.SampledFrom([]string{"a-1", "a-2", "", " "}).Draw(t, "associate")
	from := rapid.SampledFrom([]string{"", "pick-a", " "}).Draw(t, "from")
	to := rapid.SampledFrom([]string{"pick-b", "pack", "", "\t"}).Draw(t, "to")
	var wantErr error
	if strings.TrimSpace(associate) == "" || strings.TrimSpace(to) == "" {
		wantErr = ErrInvalidToken
		h.cov.reach("refused blank id")
	}
	exp := h.expiry()
	tok := &sigToken{kind: kindRealloc, exp: exp, want: sigView{A: associate, B: from, C: to, Exp: exp.UnixNano()}}
	token, r, err := h.s.MintReallocation(associate, from, to)
	h.minted(t, "MintReallocation", token, viewRealloc(r), err, wantErr, tok)
}

func (h *signerHarness) mintResched(t *rapid.T) {
	appointment := rapid.SampledFrom([]string{"ap-1", "ap-2", "", " "}).Draw(t, "appointment")
	door := rapid.SampledFrom([]string{"D1", "D2", "", "\n"}).Draw(t, "door")
	var start time.Time
	if rapid.IntRange(0, 7).Draw(t, "zeroStart") != 0 {
		start = h.clock.Add(time.Duration(rapid.Int64Range(-int64(time.Hour), 48*int64(time.Hour)).Draw(t, "startOffset")))
	}
	length := rapid.SampledFrom([]time.Duration{-time.Second, 0, time.Nanosecond, 500 * time.Millisecond, 999 * time.Millisecond, time.Second, 30 * time.Minute, 2 * time.Hour}).Draw(t, "length")
	end := start.Add(length)
	version := rapid.SampledFrom([]int64{-1, 0, 1, 7, math.MaxInt64}).Draw(t, "version")
	var wantErr error
	switch {
	case strings.TrimSpace(appointment) == "" || strings.TrimSpace(door) == "":
		wantErr = ErrInvalidToken
		h.cov.reach("refused blank id")
	case start.IsZero() || !end.After(start) || version < 0:
		wantErr = ErrInvalidToken
		h.cov.reach("refused window or version")
	}
	from, to := start.UTC().Truncate(time.Second), end.UTC().Truncate(time.Second)
	exp := h.expiry()
	tok := &sigToken{kind: kindResched, exp: exp, unverifiable: !to.After(from),
		want: sigView{A: appointment, B: door, Start: nanos(from), End: nanos(to), Version: version, Exp: exp.UnixNano()}}
	token, r, err := h.s.MintReschedule(appointment, door, start, end, version)
	h.minted(t, "MintReschedule", token, viewResched(r), err, wantErr, tok)
}

// predict is what the verifier of kind must answer for tok right now.
func (h *signerHarness) predict(tok *sigToken, kind sigKind) (string, error) {
	switch {
	case tok.kind != kind:
		return "refused foreign kind", ErrInvalidToken
	case tok.unverifiable:
		return "refused unverifiable window (O2)", ErrInvalidToken
	case !h.clock.Before(tok.exp):
		return "refused expired", ErrExpired
	}
	return "verified live", nil
}

// verifyAs runs the verifier of kind and returns what it gave back.
func (h *signerHarness) verifyAs(s *Signer, token string, kind sigKind) (sigView, error) {
	switch kind {
	case kindRelease:
		p, err := s.Verify(token)
		return viewRelease(p), err
	case kindRealloc:
		r, err := s.VerifyReallocation(token)
		return viewRealloc(r), err
	default:
		r, err := s.VerifyReschedule(token)
		return viewResched(r), err
	}
}

func (h *signerHarness) expectVerify(t *rapid.T, tok *sigToken, kind sigKind) {
	state, want := h.predict(tok, kind)
	got, err := h.verifyAs(h.s, tok.token, kind)
	switch {
	case want != nil && (!errors.Is(err, want) || got != viewOfNothing(kind)):
		t.Fatalf("verify kind %d of a kind %d token: want %v and nothing, got %+v %v", kind, tok.kind, want, got, err)
	case want == nil && (err != nil || got != tok.want):
		t.Fatalf("verify kind %d: got %+v %v, model %+v", kind, got, err, tok.want)
	}
	h.cov.reach(state)
}

// viewOfNothing is the view of the zero value a refusing verifier returns.
func viewOfNothing(kind sigKind) sigView {
	switch kind {
	case kindRelease:
		return viewRelease(Proposal{})
	case kindRealloc:
		return viewRealloc(Reallocation{})
	}
	return viewResched(Reschedule{})
}

func (h *signerHarness) pick(t *rapid.T) *sigToken {
	if len(h.tokens) == 0 {
		return nil
	}
	return h.tokens[rapid.IntRange(0, len(h.tokens)-1).Draw(t, "token")]
}

func (h *signerHarness) verify(t *rapid.T) {
	if tok := h.pick(t); tok != nil {
		h.expectVerify(t, tok, sigKind(rapid.IntRange(0, 2).Draw(t, "verifier")))
	}
}

// tamper offers an altered or foreign token: every verifier refuses it as invalid, never
// as expired and never with a value.
func (h *signerHarness) tamper(t *rapid.T) {
	tok := h.pick(t)
	if tok == nil {
		return
	}
	orig := tok.token
	var forged string
	switch rapid.IntRange(0, 4).Draw(t, "how") {
	case 0: // one character of the payload or the signature changed
		i := rapid.IntRange(0, len(orig)-1).Draw(t, "at")
		c := byte('A')
		if orig[i] == 'A' {
			c = 'B'
		}
		forged = orig[:i] + string(c) + orig[i+1:]
	case 1:
		forged = orig[:rapid.IntRange(0, len(orig)-1).Draw(t, "cut")]
	case 2:
		forged = orig + rapid.SampledFrom([]string{"A", ".", "x.y"}).Draw(t, "tail")
	case 3: // the same proposal signed with another key
		forged = h.foreign(tok)
	default: // payload of another token under this token's signature
		other := h.pick(t)
		enc, _, _ := strings.Cut(other.token, ".")
		_, sig, _ := strings.Cut(orig, ".")
		forged = enc + "." + sig
	}
	if forged == orig {
		return
	}
	for kind := kindRelease; kind <= kindResched; kind++ {
		if got, err := h.verifyAs(h.s, forged, kind); !errors.Is(err, ErrInvalidToken) || got != viewOfNothing(kind) {
			t.Fatalf("forged %q (from %q) as kind %d = %+v, %v; want ErrInvalidToken", forged, orig, kind, got, err)
		}
	}
	h.cov.reach("refused forged")
}

// foreign mints the same proposal with the other signer.
func (h *signerHarness) foreign(tok *sigToken) string {
	var token string
	switch tok.kind {
	case kindRelease:
		token, _, _ = h.other.Mint(ActionReleaseNextWork, tok.want.B, tok.want.C, tok.want.D)
	case kindRealloc:
		token, _, _ = h.other.MintReallocation(tok.want.A, tok.want.B, tok.want.C)
	default:
		token, _, _ = h.other.MintReschedule(tok.want.A, tok.want.B, time.Unix(0, tok.want.Start), time.Unix(0, tok.want.Start).Add(time.Hour), tok.want.Version)
	}
	return token
}

// advance moves the clock: a few seconds, or exactly onto (or just before) a token's expiry,
// the half-open boundary.
func (h *signerHarness) advance(t *rapid.T) {
	tok := h.pick(t)
	switch mode := rapid.IntRange(0, 3).Draw(t, "mode"); {
	case tok != nil && mode == 0 && tok.exp.After(h.clock):
		h.clock = tok.exp
	case tok != nil && mode == 1 && tok.exp.Add(-time.Nanosecond).After(h.clock):
		h.clock = tok.exp.Add(-time.Nanosecond)
	default:
		h.clock = h.clock.Add(time.Duration(rapid.Int64Range(0, int64(400*time.Second)).Draw(t, "by")))
	}
}

// check: verification never consumes and never changes, so every token answers every
// verifier exactly as the model predicts, every time.
func (h *signerHarness) check(t *rapid.T) {
	for _, tok := range h.tokens {
		for kind := kindRelease; kind <= kindResched; kind++ {
			h.expectVerify(t, tok, kind)
		}
	}
}

func runSignerModel(t *rapid.T, cov *modelCoverage) {
	h := newSignerHarness(t, cov)
	cov.repeat(t, map[string]func(*rapid.T){
		"mintRelease": h.mintRelease, "mintRealloc": h.mintRealloc, "mintResched": h.mintResched,
		"verify": h.verify, "tamper": h.tamper, "advance": h.advance,
	}, h.check)
}

// TestSignerTokenLifecycleModelProp: random mints of all three kinds (including refused
// ones), verifications by every verifier, forgeries and clock moves keep the Signer equal to
// its model: a mint is refused exactly when the model says (unsupported action, blank id,
// backwards or zero window, negative version) and then mints nothing; a minted token gives
// back exactly what was minted to its own verifier, ErrInvalidToken to the other two, and
// ErrExpired from its whole-second expiry instant on; verification never consumes a token;
// every forgery is ErrInvalidToken.
func TestSignerTokenLifecycleModelProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) { runSignerModel(t, nil) })
}

// TestSignerTokenLifecycleModelPropCoverage: the generator reaches every action and every
// outcome of the model above at rapid's default 100 checks (gremlins runs without
// -rapid.checks).
func TestSignerTokenLifecycleModelPropCoverage(t *testing.T) {
	cov := newModelCoverage()
	rapid.Check(t, func(t *rapid.T) { runSignerModel(t, cov) })
	cov.require(t, "refused unsupported action", "refused blank id", "refused window or version", "refused forged",
		"refused foreign kind", "refused unverifiable window (O2)", "refused expired", "verified live")
}

// TestTokenLengthBoundaryIsInclusiveProp: Verify reads tokens of up to 4096 characters, so a
// genuine token of exactly 4096 verifies and a longer one (4098 is the next length a token can
// have) is refused unread.
func TestTokenLengthBoundaryIsInclusiveProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Minute, &clock)
		path := rapid.StringMatching(`[a-z]{1,12}`).Draw(t, "path")
		// 4097 is not a length any token has (it needs a 4053-character raw base64 payload,
		// and raw base64 never has length 1 mod 4), so the smallest oversize token is 4098.
		for _, size := range []int{maxTokenLen, maxTokenLen + 2} {
			token, p, ok := tokenOfLength(s, path, size)
			if !ok {
				t.Fatalf("no rationale length gives a %d-character token for path %q", size, path)
			}
			_, err := s.Verify(token)
			if size <= maxTokenLen && err != nil {
				t.Fatalf("a %d-character genuine token (%q) must verify: %v", len(token), p.PathId, err)
			}
			if size > maxTokenLen && !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("a %d-character token must be ErrInvalidToken, got %v", len(token), err)
			}
		}
	})
}

// tokenOfLength mints a release token of exactly size characters by growing the rationale:
// one more ASCII byte of rationale is 4/3 more base64 characters, so it starts just short of
// the estimate and walks up.
func tokenOfLength(s *Signer, path string, size int) (string, Proposal, bool) {
	for _, source := range []string{"", "x", "xx", "xxx"} {
		empty, _, err := s.Mint(ActionReleaseNextWork, path, source, "")
		if err != nil {
			return "", Proposal{}, false
		}
		for n := max(0, (size-len(empty))*3/4-8); n < size; n++ {
			token, p, err := s.Mint(ActionReleaseNextWork, path, source, strings.Repeat("r", n))
			if err != nil || len(token) > size {
				break
			}
			if len(token) == size {
				return token, p, true
			}
		}
	}
	return "", Proposal{}, false
}
