package approval

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

var fuzzNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func fuzzSigner(tb testing.TB) *Signer {
	tb.Helper()
	s, err := NewSigner(propKey, time.Minute, func() time.Time { return fuzzNow })
	if err != nil {
		tb.Fatal(err)
	}
	return s
}

func knownRefusal(err error) bool {
	return errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrExpired)
}

func checkRelease(t *testing.T, s *Signer, token string) bool {
	t.Helper()
	p, err := s.Verify(token)
	if err != nil {
		if !knownRefusal(err) {
			t.Fatalf("Verify error %v is neither ErrInvalidToken nor ErrExpired", err)
		}
		return false
	}
	if p.Action != ActionReleaseNextWork || strings.TrimSpace(p.PathId) == "" || p.Nonce == "" || !fuzzNow.Before(p.ExpiresAt) {
		t.Fatalf("Verify accepted a malformed release proposal %+v", p)
	}
	return true
}

func checkReallocation(t *testing.T, s *Signer, token string) bool {
	t.Helper()
	r, err := s.VerifyReallocation(token)
	if err != nil {
		if !knownRefusal(err) {
			t.Fatalf("VerifyReallocation error %v is neither ErrInvalidToken nor ErrExpired", err)
		}
		return false
	}
	if strings.TrimSpace(r.AssociateId) == "" || strings.TrimSpace(r.ToPathId) == "" || r.Nonce == "" || !fuzzNow.Before(r.ExpiresAt) {
		t.Fatalf("VerifyReallocation accepted a malformed reallocation %+v", r)
	}
	return true
}

func checkReschedule(t *testing.T, s *Signer, token string) bool {
	t.Helper()
	r, err := s.VerifyReschedule(token)
	if err != nil {
		if !knownRefusal(err) {
			t.Fatalf("VerifyReschedule error %v is neither ErrInvalidToken nor ErrExpired", err)
		}
		return false
	}
	if strings.TrimSpace(r.AppointmentId) == "" || strings.TrimSpace(r.DoorCode) == "" || r.Nonce == "" ||
		!r.WindowEnd.After(r.WindowStart) || r.ExpectedVersion < 0 || !fuzzNow.Before(r.ExpiresAt) {
		t.Fatalf("VerifyReschedule accepted a malformed reschedule %+v", r)
	}
	return true
}

// verifyAll runs the three verifiers; each must either succeed with the invariants of its kind or fail with
// exactly ErrInvalidToken or ErrExpired. It returns how many verifiers accepted the token.
func verifyAll(t *testing.T, s *Signer, token string) int {
	t.Helper()
	accepted := 0
	for _, ok := range []bool{checkRelease(t, s, token), checkReallocation(t, s, token), checkReschedule(t, s, token)} {
		if ok {
			accepted++
		}
	}
	return accepted
}

// FuzzVerifyArbitraryToken: any string offered as a confirmation token never panics and is never accepted by
// any of the three verifiers (it carries no valid signature), and the refusal is a documented sentinel.
func FuzzVerifyArbitraryToken(f *testing.F) {
	s := fuzzSigner(f)
	for _, seed := range []string{"", ".", "a.b", "..", strings.Repeat("a", maxTokenLen+1)} {
		f.Add(seed)
	}
	// a fixed nonce: fuzz workers are separate processes, so a minted token would differ between them
	tok, err := s.seal([wireStrings]string{string(ActionReleaseNextWork), "p1", "deterministic", "why", "n1"}, fuzzNow.Add(time.Minute))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(tok)
	f.Add(tok + ".x")
	f.Fuzz(func(t *testing.T, token string) {
		if token == "" {
			// the one input that is not even shaped like a token
			if verifyAll(t, s, token) != 0 {
				t.Fatal("the empty token was accepted")
			}
			return
		}
		if got := verifyAll(t, s, token); got != 0 && token != tok {
			t.Fatalf("token %q accepted by %d verifier(s) without being minted", token, got)
		}
	})
}

// FuzzVerifySignedPayload: a payload that carries a VALID signature but arbitrary content exercises the
// positional decoder and the per-kind checks: no verifier panics, each accepted result satisfies the
// invariants of its kind, and one payload is accepted by at most one kind (the action tells them apart).
func FuzzVerifySignedPayload(f *testing.F) {
	s := fuzzSigner(f)
	exp := fuzzNow.Add(time.Minute).Unix()
	good, _ := encode([wireStrings]string{string(ActionReleaseNextWork), "p1", "deterministic", "why", "n1"}, time.Unix(exp, 0))
	f.Add(good)
	for _, seed := range []string{
		``, `[]`, `null`, `{}`, `[1,2,3,4,5,6]`,
		`["release_next_work","p","d","r","n",1793016300]`,
		`["reschedule_appointment","a","D","2026-12-05T13:00:00Z/2026-12-05T14:00:00Z#3","n",4102444800]`,
		`["reschedule_appointment","a","D","2026-12-05T13:00:00Z/2026-12-05T13:00:00Z#3","n",4102444800]`,
		`["reallocate_labor","a","p1","p2","n",4102444800]`,
		`["reallocate_labor","a","p1","p2","n",4102444800]trailing`,
		`["release_next_work","p","d","r","n",4102444800.5]`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		enc := base64.RawURLEncoding.EncodeToString(payload)
		if accepted := verifyAll(t, s, enc+"."+s.sign(enc)); accepted > 1 {
			t.Fatalf("payload %q accepted as %d token kinds", payload, accepted)
		}
	})
}

// FuzzUnpackSlot: any string either fails to unpack or yields a forward window and a canonical non-negative
// version, and packing what was unpacked unpacks to the same slot (pack and unpack agree).
func FuzzUnpackSlot(f *testing.F) {
	for _, seed := range []string{
		"", "#", "/#", "2026-12-05T13:00:00Z/2026-12-05T14:00:00Z#3",
		"2026-12-05T13:00:00Z/2026-12-05T13:00:00Z#3", "2026-12-05T13:00:00+02:00/2026-12-05T14:00:00Z#0",
		"2026-12-05T13:00:00Z/2026-12-05T14:00:00Z#03", "2026-12-05T13:00:00Z/2026-12-05T14:00:00Z#-1",
		"2026-12-05T13:00:00.5Z/2026-12-05T14:00:00Z#9223372036854775807",
		// UTC years outside 0000-9999 must not unpack: they cannot be packed again.
		"0000-01-01T00:00:00+00:01/0000-01-01T00:00:00Z#0",
		"9999-12-31T22:00:00Z/9999-12-31T23:59:00-00:01#0",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		start, end, version, ok := unpackSlot(s)
		if !ok {
			return
		}
		if !end.After(start) || version < 0 || start.Location() != time.UTC || end.Location() != time.UTC {
			t.Fatalf("unpackSlot(%q) = %v %v %d", s, start, end, version)
		}
		r := Reschedule{WindowStart: start, WindowEnd: end, ExpectedVersion: version}
		start2, end2, version2, ok2 := unpackSlot(packSlot(r))
		// packSlot formats at whole-second precision, so only the whole-second window is compared.
		if end.Truncate(time.Second).After(start.Truncate(time.Second)) {
			if !ok2 || !start2.Equal(start.Truncate(time.Second)) || !end2.Equal(end.Truncate(time.Second)) || version2 != version {
				t.Fatalf("unpackSlot(packSlot(%q)) = %v %v %d %v", s, start2, end2, version2, ok2)
			}
		}
	})
}
