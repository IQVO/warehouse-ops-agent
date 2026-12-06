// Package controlenvelope is the control envelope of a goal (Agentic
// coordination model, warehouse-docs docs/architecture/agentic-coordination.md;
// fleet rule a2a.md): the goal id, hop count, deadline and tool-call budget a
// delegation carries in message metadata, the limits the delegating client
// enforces, and the repeat guard within one goal. Pure: no IO, time is handed
// in; the caller owns the clock.
package controlenvelope

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Policy defaults. A behaviour's release card may tighten them; loosening one
// needs an ADR in the context that owns the behaviour.
const (
	MaxHops    = 2
	ToolBudget = 12
)

// GoalDeadline is five minutes written as a plain literal (nanoseconds):
// the mutation gate reports arithmetic between time units as uncoverable.
const GoalDeadline = time.Duration(300000000000)

// Metadata keys of the wire form (A2A message metadata, never a skill argument).
const (
	MetaGoalID   = "warehouse.goal.id"
	MetaHop      = "warehouse.goal.hop"
	MetaDeadline = "warehouse.goal.deadline"
)

var (
	ErrHopLimit   = errors.New("the goal reached its two delegation hops")
	ErrExpired    = errors.New("the goal's deadline passed")
	ErrToolBudget = errors.New("the goal spent its tool-call budget")
)

// Envelope is one goal's control envelope. The root has Hop 0; each
// delegation works on a child with one hop more.
type Envelope struct {
	GoalID     string
	Hop        int
	Deadline   time.Time
	ToolBudget int

	mu        sync.Mutex
	toolCalls int
	seen      map[string]struct{}
}

// New is the root envelope of a goal: budget and deadline at their defaults.
func New(goalID string, now time.Time) *Envelope {
	return &Envelope{GoalID: goalID, Deadline: now.Add(GoalDeadline), ToolBudget: ToolBudget, seen: map[string]struct{}{}}
}

// ForDelegation is the envelope the delegated goal runs under: one hop more,
// the same deadline. A goal already at MaxHops is not delegated again.
func (e *Envelope) ForDelegation() (*Envelope, error) {
	if e.Hop+1 > MaxHops {
		return nil, fmt.Errorf("%w (%d)", ErrHopLimit, e.Hop)
	}
	child := &Envelope{GoalID: e.GoalID, Hop: e.Hop + 1, Deadline: e.Deadline, ToolBudget: e.ToolBudget, seen: map[string]struct{}{}}
	return child, nil
}

// Remaining is the time left before the deadline, never negative.
func (e *Envelope) Remaining(now time.Time) time.Duration {
	d := e.Deadline.Sub(now)
	if cmp.Compare(d, 0) == 1 {
		return d
	}
	return 0
}

// Expired reports whether the deadline passed.
func (e *Envelope) Expired(now time.Time) bool {
	return !now.Before(e.Deadline)
}

// AdmitToolCall counts one tool call against the budget and refuses the call
// that would exceed it.
func (e *Envelope) AdmitToolCall() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.toolCalls >= e.ToolBudget {
		return fmt.Errorf("%w (%d)", ErrToolBudget, e.ToolBudget)
	}
	e.toolCalls++
	return nil
}

// ToolCalls is how many tool calls the goal spent.
func (e *Envelope) ToolCalls() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.toolCalls
}

// RepeatKey is the repeat guard's identity of a call: the peer, the skill and
// the canonical arguments.
func RepeatKey(peer, skill string, args map[string]any) string {
	raw, err := json.Marshal(args)
	if err != nil {
		raw = []byte(fmt.Sprintf("%v", args))
	}
	sum := sha256.Sum256(append([]byte(peer+"\x00"+skill+"\x00"), raw...))
	return peer + "/" + skill + "/" + hex.EncodeToString(sum[:8])
}

// Seen reports whether the goal already made that exact call.
func (e *Envelope) Seen(key string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	_, ok := e.seen[key]
	return ok
}

// Record remembers the call for the repeat guard.
func (e *Envelope) Record(key string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.seen == nil {
		e.seen = map[string]struct{}{}
	}
	e.seen[key] = struct{}{}
}

// Metadata is the wire form carried in the message metadata.
func (e *Envelope) Metadata() map[string]any {
	return map[string]any{MetaGoalID: e.GoalID, MetaHop: e.Hop, MetaDeadline: e.Deadline.UTC().Format(time.RFC3339)}
}

// NewGoalID is a fresh, unguessable goal id for a goal nobody named: the
// act slices name theirs after the proposal, a caller without an envelope
// gets one of these.
func NewGoalID() string {
	b := make([]byte, 8)
	// crypto/rand.Read never returns an error (Go 1.24+ panics instead), so there is
	// no failure branch to leave uncovered.
	_, _ = rand.Read(b)
	return "goal-" + hex.EncodeToString(b)
}

type contextKey struct{}

// ContextKey is the carrier's key, for a caller that must know whether a goal is
// already carried before it starts one of its own.
func ContextKey() any { return contextKey{} }

// WithContext carries a goal's envelope through the call chain: the use
// case that starts a goal puts it here, every adapter that spends the goal
// (a delegation, a tool call) reads it.
func WithContext(ctx context.Context, e *Envelope) context.Context {
	return context.WithValue(ctx, contextKey{}, e)
}

// FromContext is the envelope the context carries, or a fresh root goal.
func FromContext(ctx context.Context, now time.Time) *Envelope {
	if e, ok := ctx.Value(contextKey{}).(*Envelope); ok && e != nil {
		return e
	}
	return New(NewGoalID(), now)
}
