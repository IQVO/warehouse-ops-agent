package approval

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ActionRescheduleAppointment is the third act-enabled lever (ADR 0035, act
// slice #3): move ONE at-risk dock appointment to a proposed window on its
// own door, delegated to dock-scheduling's book_or_reschedule_appointment A2A
// skill with operation=reschedule. It has its own token kind: a release or a
// reallocation token is not redeemable here and a reschedule token is not
// redeemable as either.
const ActionRescheduleAppointment Action = "reschedule_appointment"

// RescheduleProposalIdPrefix starts every reschedule proposal id.
const RescheduleProposalIdPrefix = "ydp-"

// Reschedule is what a reschedule confirmation token binds: the EXACT
// change the human was shown — the appointment, its door, the new window and
// the version the proposal was read at (the peer's optimistic-concurrency
// guard, so an appointment changed since is refused, never overwritten).
type Reschedule struct {
	AppointmentId   string
	DoorCode        string
	WindowStart     time.Time
	WindowEnd       time.Time
	ExpectedVersion int64
	Nonce           string
	ExpiresAt       time.Time
}

// ProposalId is the stable id of this proposal, derived from the single-use
// nonce, so the id in the approve URL, the token, the idempotency key sent
// to dock-scheduling and the attribution it records are one and the same.
func (r Reschedule) ProposalId() string { return RescheduleProposalIdPrefix + r.Nonce }

// MintReschedule builds the proposal for one change and returns its signed
// token with the bound proposal. The appointment, the door and a non-empty,
// forward window are required.
func (s *Signer) MintReschedule(appointmentId, doorCode string, windowStart, windowEnd time.Time, expectedVersion int64) (string, Reschedule, error) {
	if strings.TrimSpace(appointmentId) == "" || strings.TrimSpace(doorCode) == "" {
		return "", Reschedule{}, fmt.Errorf("%w: appointment id and door code are required", ErrInvalidToken)
	}
	if windowStart.IsZero() || !windowEnd.After(windowStart) || expectedVersion < 0 {
		return "", Reschedule{}, fmt.Errorf("%w: a forward window and a non-negative version are required", ErrInvalidToken)
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", Reschedule{}, fmt.Errorf("approval: generating nonce: %w", err)
	}
	r := Reschedule{
		AppointmentId:   appointmentId,
		DoorCode:        doorCode,
		WindowStart:     windowStart.UTC().Truncate(time.Second),
		WindowEnd:       windowEnd.UTC().Truncate(time.Second),
		ExpectedVersion: expectedVersion,
		Nonce:           hex.EncodeToString(nonce),
		ExpiresAt:       s.now().UTC().Add(s.ttl).Truncate(time.Second),
	}
	token, err := s.seal([wireStrings]string{string(ActionRescheduleAppointment), r.AppointmentId, r.DoorCode, packSlot(r), r.Nonce}, r.ExpiresAt)
	if err != nil {
		return "", Reschedule{}, err
	}
	return token, r, nil
}

// VerifyReschedule authenticates a reschedule token (constant-time) and
// checks it has not expired (half-open, like Verify). A forged, tampered,
// foreign-kind or malformed token is ErrInvalidToken; a genuine one past its
// expiry is ErrExpired.
func (s *Signer) VerifyReschedule(token string) (Reschedule, error) {
	f, exp, err := s.open(token)
	if err != nil {
		return Reschedule{}, err
	}
	if Action(f[0]) != ActionRescheduleAppointment || strings.TrimSpace(f[1]) == "" || strings.TrimSpace(f[2]) == "" || f[4] == "" {
		return Reschedule{}, ErrInvalidToken
	}
	start, end, version, ok := unpackSlot(f[3])
	if !ok {
		return Reschedule{}, ErrInvalidToken
	}
	r := Reschedule{AppointmentId: f[1], DoorCode: f[2], WindowStart: start, WindowEnd: end, ExpectedVersion: version, Nonce: f[4], ExpiresAt: exp}
	if err := s.live(r.ExpiresAt); err != nil {
		return Reschedule{}, err
	}
	return r, nil
}

// packSlot puts the new window and the expected version in ONE positional
// field, so the five-string wire shape shared by every token kind does not
// change: "<start RFC3339 UTC>/<end RFC3339 UTC>#<version>".
func packSlot(r Reschedule) string {
	return r.WindowStart.Format(time.RFC3339) + "/" + r.WindowEnd.Format(time.RFC3339) + "#" + strconv.FormatInt(r.ExpectedVersion, 10)
}

func unpackSlot(s string) (start, end time.Time, version int64, ok bool) {
	window, ver, found := strings.Cut(s, "#")
	if !found {
		return
	}
	from, to, found := strings.Cut(window, "/")
	if !found {
		return
	}
	var err error
	if start, err = time.Parse(time.RFC3339, from); err != nil {
		return time.Time{}, time.Time{}, 0, false
	}
	if end, err = time.Parse(time.RFC3339, to); err != nil || !end.After(start) {
		return time.Time{}, time.Time{}, 0, false
	}
	if version, err = strconv.ParseInt(ver, 10, 64); err != nil || version < 0 || strconv.FormatInt(version, 10) != ver {
		return time.Time{}, time.Time{}, 0, false
	}
	// An offset can move a window outside the years RFC3339 can write (0000-9999): packSlot could not
	// format it back.
	if start.UTC().Year() < 0 || end.UTC().Year() > 9999 {
		return time.Time{}, time.Time{}, 0, false
	}
	return start.UTC(), end.UTC(), version, true
}
