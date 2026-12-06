package a2a

import (
	"context"
	"time"

	"github.com/sony/gobreaker/v2"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
	"github.com/claudioed/warehouse-ops-agent/internal/resilience"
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

// peerBreakerRecorder receives every peer breaker's state changes once the
// wiring sets it; read at transition time, so a recorder set after the peers
// were built still sees their changes. nil is the documented no-op.
var peerBreakerRecorder resilience.StateRecorder

// SetPeerBreakerRecorder wires the breaker state metric of every peer.
func SetPeerBreakerRecorder(r resilience.StateRecorder) { peerBreakerRecorder = r }

// WithEnvelope carries a goal's control envelope through the call chain (the
// domain carrier; kept here for the transport's callers and tests).
func WithEnvelope(ctx context.Context, e *controlenvelope.Envelope) context.Context {
	return controlenvelope.WithContext(ctx, e)
}

// EnvelopeFrom is the envelope the context carries, or a fresh root goal.
func EnvelopeFrom(ctx context.Context, now time.Time) *controlenvelope.Envelope {
	return controlenvelope.FromContext(ctx, now)
}

// newPeerBreaker is the per-peer circuit breaker over one skill call.
// Interval is the closed-state window that forgets old failures, Open the
// time an open breaker waits before it lets one probe through (MaxRequests).
// dependency labels the state metric.
func newPeerBreaker(interval, open time.Duration, dependency string) *gobreaker.CircuitBreaker[answer] {
	return gobreaker.NewCircuitBreaker[answer](gobreaker.Settings{
		Name:        "a2a-peer",
		MaxRequests: 1, // a half-open breaker lets exactly one probe through
		Interval:    interval,
		Timeout:     open,
		ReadyToTrip: func(c gobreaker.Counts) bool { return c.ConsecutiveFailures >= BreakerFailures },
		OnStateChange: func(name string, from, to gobreaker.State) {
			resilience.RecordStateChange(dependency, peerBreakerRecorder)(name, from, to)
		},
	})
}
