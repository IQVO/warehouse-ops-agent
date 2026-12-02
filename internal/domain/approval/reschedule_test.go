package approval_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/approval"
)

var (
	rsStart = time.Date(2026, 12, 2, 15, 30, 0, 0, time.UTC)
	rsEnd   = rsStart.Add(time.Hour)
)

func TestRescheduleRoundTripBindsTheExactChange(t *testing.T) {
	s := newSigner(t, key32, t0)
	tok, r, err := s.MintReschedule("appt-1", "D1", rsStart, rsEnd, 7)
	if err != nil {
		t.Fatalf("MintReschedule: %v", err)
	}
	if !r.ExpiresAt.Equal(t0.Add(5*time.Minute)) || r.Nonce == "" {
		t.Fatalf("reschedule = %+v", r)
	}
	got, err := s.VerifyReschedule(tok)
	if err != nil {
		t.Fatalf("VerifyReschedule: %v", err)
	}
	if got.AppointmentId != "appt-1" || got.DoorCode != "D1" || !got.WindowStart.Equal(rsStart) || !got.WindowEnd.Equal(rsEnd) || got.ExpectedVersion != 7 || got.Nonce != r.Nonce || !got.ExpiresAt.Equal(r.ExpiresAt) {
		t.Fatalf("verified = %+v, minted = %+v", got, r)
	}
	if got.ProposalId() != "ydp-"+r.Nonce || !strings.HasPrefix(got.ProposalId(), approval.RescheduleProposalIdPrefix) {
		t.Fatalf("proposal id = %q", got.ProposalId())
	}
}

func TestRescheduleSubSecondsAreTruncatedSoTheHumanSeesWhatTheTokenSays(t *testing.T) {
	s := newSigner(t, key32, t0)
	_, r, err := s.MintReschedule("appt-1", "D1", rsStart.Add(123*time.Millisecond), rsEnd.Add(900*time.Millisecond), 0)
	if err != nil || !r.WindowStart.Equal(rsStart) || !r.WindowEnd.Equal(rsEnd) {
		t.Fatalf("reschedule = %+v err = %v", r, err)
	}
}

func TestRescheduleNoncesAreUnique(t *testing.T) {
	s := newSigner(t, key32, t0)
	_, a, _ := s.MintReschedule("a", "D", rsStart, rsEnd, 1)
	_, b, _ := s.MintReschedule("a", "D", rsStart, rsEnd, 1)
	if a.Nonce == b.Nonce || a.ProposalId() == b.ProposalId() {
		t.Fatal("two mints produced the same nonce / proposal id")
	}
}

func TestMintRescheduleRefusesWhatCannotBeBound(t *testing.T) {
	s := newSigner(t, key32, t0)
	for name, f := range map[string]func() error{
		"empty appointment": func() error { _, _, e := s.MintReschedule("", "D1", rsStart, rsEnd, 1); return e },
		"blank door":        func() error { _, _, e := s.MintReschedule("a", "  ", rsStart, rsEnd, 1); return e },
		"zero start":        func() error { _, _, e := s.MintReschedule("a", "D1", time.Time{}, rsEnd, 1); return e },
		"end not after":     func() error { _, _, e := s.MintReschedule("a", "D1", rsStart, rsStart, 1); return e },
		"negative version":  func() error { _, _, e := s.MintReschedule("a", "D1", rsStart, rsEnd, -1); return e },
	} {
		if err := f(); !errors.Is(err, approval.ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestVerifyRescheduleRejectsTamperedForeignAndExpiredTokens(t *testing.T) {
	s := newSigner(t, key32, t0)
	tok, _, _ := s.MintReschedule("appt-1", "D1", rsStart, rsEnd, 7)
	_, sig, _ := strings.Cut(tok, ".")
	other, _, _ := s.MintReschedule("appt-2", "D1", rsStart, rsEnd, 7)
	otherPayload, _, _ := strings.Cut(other, ".")
	if _, err := s.VerifyReschedule(otherPayload + "." + sig); !errors.Is(err, approval.ErrInvalidToken) {
		t.Fatalf("swapped payload err = %v, want ErrInvalidToken", err)
	}
	if _, err := newSigner(t, "ffffffffffffffffffffffffffffffff", t0).VerifyReschedule(tok); !errors.Is(err, approval.ErrInvalidToken) {
		t.Fatalf("wrong key err = %v, want ErrInvalidToken", err)
	}
	if _, err := s.VerifyReschedule(""); !errors.Is(err, approval.ErrInvalidToken) {
		t.Fatalf("empty token err = %v", err)
	}
	later := newSigner(t, key32, t0.Add(5*time.Minute))
	if _, err := later.VerifyReschedule(tok); !errors.Is(err, approval.ErrExpired) {
		t.Fatalf("expired err = %v, want ErrExpired (half-open at the expiry instant)", err)
	}
}

// The three token kinds are mutually unredeemable.
func TestRescheduleTokensAreAKindOfTheirOwn(t *testing.T) {
	s := newSigner(t, key32, t0)
	resched, _, _ := s.MintReschedule("appt-1", "D1", rsStart, rsEnd, 7)
	release, _, _ := s.Mint(approval.ActionReleaseNextWork, "pick", "deterministic", "r")
	realloc, _, _ := s.MintReallocation("a", "pick", "pack")
	if _, err := s.Verify(resched); !errors.Is(err, approval.ErrInvalidToken) {
		t.Errorf("a reschedule token verified as a release token: %v", err)
	}
	if _, err := s.VerifyReallocation(resched); !errors.Is(err, approval.ErrInvalidToken) {
		t.Errorf("a reschedule token verified as a reallocation token: %v", err)
	}
	if _, err := s.VerifyReschedule(release); !errors.Is(err, approval.ErrInvalidToken) {
		t.Errorf("a release token verified as a reschedule token: %v", err)
	}
	if _, err := s.VerifyReschedule(realloc); !errors.Is(err, approval.ErrInvalidToken) {
		t.Errorf("a reallocation token verified as a reschedule token: %v", err)
	}
}
