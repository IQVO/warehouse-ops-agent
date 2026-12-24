package approval

import (
	"errors"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var propKey = []byte("0123456789abcdef0123456789abcdef")

// propNow is the clock origin of every property below.
var propNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// propSigner is a signer on a clock the test moves.
func propSigner(t *rapid.T, key []byte, ttl time.Duration, clock *time.Time) *Signer {
	s, err := NewSigner(key, ttl, func() time.Time { return *clock })
	if err != nil {
		t.Fatalf("NewSigner: %v", err)
	}
	return s
}

func propText() *rapid.Generator[string] { return rapid.StringN(0, 120, 400) }

func propId() *rapid.Generator[string] {
	return rapid.StringN(1, 60, 200).Filter(func(s string) bool { return strings.TrimSpace(s) != "" })
}

func propTTL() *rapid.Generator[time.Duration] {
	return rapid.Map(rapid.Int64Range(1, 3600), func(n int64) time.Duration { return time.Duration(n) * time.Second })
}

// TestReleaseTokenRoundTripAndExpiryProp: for any proposal text, Mint then Verify gives back exactly the
// proposal Mint showed the human; the token is live strictly before ExpiresAt (half-open) and ErrExpired
// from that instant on, never ErrInvalidToken.
func TestReleaseTokenRoundTripAndExpiryProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		ttl := propTTL().Draw(t, "ttl")
		s := propSigner(t, propKey, ttl, &clock)
		path, source, why := propId().Draw(t, "path"), propText().Draw(t, "source"), propText().Draw(t, "rationale")
		token, p, err := s.Mint(ActionReleaseNextWork, path, source, why)
		if err != nil {
			t.Fatalf("Mint: %v", err)
		}
		if want := propNow.Add(ttl); !p.ExpiresAt.Equal(want) {
			t.Fatalf("ExpiresAt = %v, want now+ttl = %v", p.ExpiresAt, want)
		}
		got, err := s.Verify(token)
		if err != nil || got.Action != p.Action || got.PathId != path || got.Source != source || got.Rationale != why ||
			got.Nonce != p.Nonce || !got.ExpiresAt.Equal(p.ExpiresAt) {
			t.Fatalf("Verify = %+v, %v; minted %+v", got, err, p)
		}
		clock = p.ExpiresAt.Add(time.Duration(rapid.Int64Range(-int64(ttl), 3600*int64(time.Second)).Draw(t, "offset")))
		_, err = s.Verify(token)
		switch live := clock.Before(p.ExpiresAt); {
		case live && err != nil:
			t.Fatalf("at %v (< expiry %v) Verify = %v, want nil", clock, p.ExpiresAt, err)
		case !live && !errors.Is(err, ErrExpired):
			t.Fatalf("at %v (>= expiry %v) Verify = %v, want ErrExpired", clock, p.ExpiresAt, err)
		}
	})
}

// TestMintRefusesWhatIsNotActEnabledProp: only release_next_work is act-enabled; every other action, and a
// blank path, is refused at mint time and yields no token.
func TestMintRefusesWhatIsNotActEnabledProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Minute, &clock)
		action := Action(rapid.StringN(0, 30, 60).Draw(t, "action"))
		path := rapid.StringN(0, 20, 60).Draw(t, "path")
		token, _, err := s.Mint(action, path, "deterministic", "r")
		ok := action == ActionReleaseNextWork && strings.TrimSpace(path) != ""
		switch {
		case ok && err != nil:
			t.Fatalf("Mint(%q, %q) refused: %v", action, path, err)
		case !ok && (err == nil || token != ""):
			t.Fatalf("Mint(%q, %q) = %q, %v; want a refusal and no token", action, path, token, err)
		case !ok && action != ActionReleaseNextWork && !errors.Is(err, ErrUnsupportedAction):
			t.Fatalf("Mint(%q) = %v, want ErrUnsupportedAction", action, err)
		}
	})
}

// TestATamperedOrForeignTokenNeverVerifiesProp: changing any one byte, truncating, extending, or signing with
// another key makes every verifier answer ErrInvalidToken (never success, never ErrExpired).
func TestATamperedOrForeignTokenNeverVerifiesProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Minute, &clock)
		other := propSigner(t, []byte("fedcba9876543210fedcba9876543210"), time.Minute, &clock)
		minted := map[string]string{}
		minted["release"], _, _ = s.Mint(ActionReleaseNextWork, "p1", "deterministic", "why")
		minted["reallocation"], _, _ = s.MintReallocation("a1", "p1", "p2")
		minted["reschedule"], _, _ = s.MintReschedule("ap1", "D1", propNow.Add(time.Hour), propNow.Add(2*time.Hour), 3)
		kind := rapid.SampledFrom([]string{"release", "reallocation", "reschedule"}).Draw(t, "kind")
		token := minted[kind]
		verify := func(sg *Signer, tok string) error {
			switch kind {
			case "release":
				_, err := sg.Verify(tok)
				return err
			case "reallocation":
				_, err := sg.VerifyReallocation(tok)
				return err
			}
			_, err := sg.VerifyReschedule(tok)
			return err
		}
		if err := verify(s, token); err != nil {
			t.Fatalf("untampered %s token: %v", kind, err)
		}
		if err := verify(other, token); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("a token signed by another key: %v, want ErrInvalidToken", err)
		}
		i := rapid.IntRange(0, len(token)-1).Draw(t, "index")
		repl := rapid.Byte().Filter(func(b byte) bool { return b != token[i] }).Draw(t, "replacement")
		variants := []string{
			token[:i] + string([]byte{repl}) + token[i+1:],
			token[:i],
			token + string([]byte{repl}),
		}
		for _, v := range variants {
			if err := verify(s, v); !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("tampered token %q verified as %v, want ErrInvalidToken", v, err)
			}
		}
	})
}

// TestTokenKindsAreNotInterchangeableProp: a token of one kind is never redeemable as another kind.
func TestTokenKindsAreNotInterchangeableProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Minute, &clock)
		id1, id2, id3 := propId().Draw(t, "id1"), propId().Draw(t, "id2"), propId().Draw(t, "id3")
		rel, _, err := s.Mint(ActionReleaseNextWork, id1, "llm", "r")
		realloc, _, err2 := s.MintReallocation(id1, id2, id3)
		resched, _, err3 := s.MintReschedule(id1, id2, propNow.Add(time.Hour), propNow.Add(2*time.Hour), 0)
		if err != nil || err2 != nil || err3 != nil {
			t.Fatalf("mint: %v %v %v", err, err2, err3)
		}
		if _, err := s.VerifyReallocation(rel); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("release token redeemed as reallocation: %v", err)
		}
		if _, err := s.VerifyReschedule(rel); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("release token redeemed as reschedule: %v", err)
		}
		if _, err := s.Verify(realloc); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("reallocation token redeemed as release: %v", err)
		}
		if _, err := s.VerifyReschedule(realloc); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("reallocation token redeemed as reschedule: %v", err)
		}
		if _, err := s.Verify(resched); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("reschedule token redeemed as release: %v", err)
		}
		if _, err := s.VerifyReallocation(resched); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("reschedule token redeemed as reallocation: %v", err)
		}
	})
}

// TestReallocationAndRescheduleRoundTripProp: both token kinds give back exactly what was minted. Windows are
// drawn with sub-second precision; Observation O2 (PBT.md) skips the one case where truncation to whole seconds
// empties the window.
func TestReallocationAndRescheduleRoundTripProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Duration(rapid.Int64Range(1, 3600).Draw(t, "ttl"))*time.Second, &clock)
		assoc, from, to := propId().Draw(t, "associate"), propText().Draw(t, "from"), propId().Draw(t, "to")
		token, r, err := s.MintReallocation(assoc, from, to)
		if err != nil {
			t.Fatalf("MintReallocation: %v", err)
		}
		got, err := s.VerifyReallocation(token)
		if err != nil || got.AssociateId != assoc || got.FromPathId != from || got.ToPathId != to || got.Nonce != r.Nonce ||
			!got.ExpiresAt.Equal(r.ExpiresAt) || got.ProposalId() != ProposalIdPrefix+r.Nonce {
			t.Fatalf("VerifyReallocation = %+v, %v; minted %+v", got, err, r)
		}

		checkRescheduleRoundTrip(t, s)
	})
}

func checkRescheduleRoundTrip(t *rapid.T, s *Signer) {
	appt, door := propId().Draw(t, "appointment"), propId().Draw(t, "door")
	start := time.Unix(rapid.Int64Range(-62135596799, 253402300799-8*24*3600).Draw(t, "start"), rapid.Int64Range(0, 999999999).Draw(t, "startNs")).UTC()
	end := start.Add(time.Duration(rapid.Int64Range(1, 7*24*3600*1000).Draw(t, "spanMs")) * time.Millisecond)
	version := rapid.Int64Range(0, 1<<62).Draw(t, "version")
	if !end.Truncate(time.Second).After(start.Truncate(time.Second)) {
		return // Observation O2
	}
	rtoken, rr, err := s.MintReschedule(appt, door, start, end, version)
	if err != nil {
		t.Fatalf("MintReschedule(%v, %v): %v", start, end, err)
	}
	rgot, err := s.VerifyReschedule(rtoken)
	if err != nil || rgot.AppointmentId != appt || rgot.DoorCode != door || rgot.ExpectedVersion != version ||
		!rgot.WindowStart.Equal(start.Truncate(time.Second)) || !rgot.WindowEnd.Equal(end.Truncate(time.Second)) ||
		rgot.Nonce != rr.Nonce || !rgot.ExpiresAt.Equal(rr.ExpiresAt) {
		t.Fatalf("VerifyReschedule = %+v, %v; minted %+v", rgot, err, rr)
	}
}

// TestRescheduleMintRefusesAnInvalidWindowProp: blank ids, a zero start, a window that is not forward and a
// negative version are refused with ErrInvalidToken and no token.
func TestRescheduleMintRefusesAnInvalidWindowProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Minute, &clock)
		appt, door := rapid.StringN(0, 5, 10).Draw(t, "appointment"), rapid.StringN(0, 5, 10).Draw(t, "door")
		start := propNow.Add(time.Duration(rapid.Int64Range(-5, 5).Draw(t, "startMin")) * time.Minute)
		end := propNow.Add(time.Duration(rapid.Int64Range(-5, 5).Draw(t, "endMin")) * time.Minute)
		version := rapid.Int64Range(-2, 2).Draw(t, "version")
		token, _, err := s.MintReschedule(appt, door, start, end, version)
		valid := strings.TrimSpace(appt) != "" && strings.TrimSpace(door) != "" && end.After(start) && version >= 0
		switch {
		case valid && err != nil:
			t.Fatalf("a valid reschedule was refused: %v", err)
		case !valid && (!errors.Is(err, ErrInvalidToken) || token != ""):
			t.Fatalf("MintReschedule(%q, %q, %v, %v, %d) = %q, %v; want ErrInvalidToken and no token", appt, door, start, end, version, token, err)
		}
	})
}

// TestOversizeTokensAreRefusedNeverMisreadProp: Verify bounds untrusted input at 4096 characters, so a token
// longer than that (Observation O1: Mint does not bound the rationale) is ErrInvalidToken, and a shorter one
// verifies.
func TestOversizeTokensAreRefusedNeverMisreadProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		clock := propNow
		s := propSigner(t, propKey, time.Minute, &clock)
		why := strings.Repeat("r", rapid.IntRange(1, 6000).Draw(t, "length"))
		token, p, err := s.Mint(ActionReleaseNextWork, "p1", "deterministic", why)
		if err != nil {
			t.Fatalf("Mint: %v", err)
		}
		got, err := s.Verify(token)
		if len(token) > maxTokenLen {
			if !errors.Is(err, ErrInvalidToken) {
				t.Fatalf("a %d character token verified: %v", len(token), err)
			}
			return
		}
		if err != nil || got.Rationale != why || got.Nonce != p.Nonce {
			t.Fatalf("a %d character token: %+v, %v", len(token), got, err)
		}
	})
}

// TestSignerConstructionRefusesWeakKeysAndSillyTTLsProp: NewSigner never defaults silently.
func TestSignerConstructionRefusesWeakKeysAndSillyTTLsProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		key := rapid.SliceOfN(rapid.Byte(), 0, 64).Draw(t, "key")
		ttl := time.Duration(rapid.Int64Range(-10, 4000).Draw(t, "ttlSeconds")) * time.Second
		s, err := NewSigner(key, ttl, nil)
		ok := len(key) >= minKeyBytes && ttl > 0 && ttl <= maxTTL
		if ok != (err == nil && s != nil) {
			t.Fatalf("NewSigner(len %d, %v): signer=%v err=%v, want ok=%v", len(key), ttl, s != nil, err, ok)
		}
	})
}
