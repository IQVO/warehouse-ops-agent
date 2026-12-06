package a2a

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"github.com/sony/gobreaker/v2"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
)

// Peer breaker policy (fleet rule a2a.md, control envelope): open after three
// consecutive failures in sixty seconds, half-open after thirty.
const (
	BreakerFailures = 3
	BreakerInterval = 60 * time.Second
	BreakerOpen     = 30 * time.Second
)

// peerCircuitAttr marks a span whose call the breaker refused.
const peerCircuitAttr = "warehouse.peer.circuit"

type envelopeKey struct{}

// WithEnvelope carries a goal's control envelope through the call chain. The
// A2A transport reads it; a caller that passes none gets a fresh root per
// ask (hop 1 on the wire), so every delegation carries the envelope anyway.
func WithEnvelope(ctx context.Context, e *controlenvelope.Envelope) context.Context {
	return context.WithValue(ctx, envelopeKey{}, e)
}

// EnvelopeFrom is the envelope the context carries, or a fresh root goal.
func EnvelopeFrom(ctx context.Context, now time.Time) *controlenvelope.Envelope {
	if e, ok := ctx.Value(envelopeKey{}).(*controlenvelope.Envelope); ok && e != nil {
		return e
	}
	return controlenvelope.New(newGoalID(), now)
}

func newGoalID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "goal-untracked"
	}
	return "goal-" + hex.EncodeToString(b)
}

// newPeerBreaker is the per-peer circuit breaker over one skill call.
// Interval is the closed-state window that forgets old failures, Open the
// time an open breaker waits before it lets one probe through (MaxRequests).
func newPeerBreaker(interval, open time.Duration) *gobreaker.CircuitBreaker[answer] {
	return gobreaker.NewCircuitBreaker[answer](gobreaker.Settings{
		Name: "a2a-peer",
		// MaxRequests 1: a half-open breaker lets exactly one probe through.
		MaxRequests: 1,
		Interval:    interval,
		Timeout:     open,
		ReadyToTrip: func(c gobreaker.Counts) bool { return c.ConsecutiveFailures >= BreakerFailures },
	})
}
