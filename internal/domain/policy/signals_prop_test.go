package policy

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// spIdleShare is the reference reading of "idle share" as an exact rational: idle / (task +
// idle), or no share at all when there is nothing measured.
func spIdleShare(task, idle int64) (num, den int64, ok bool) {
	if task+idle <= 0 {
		return 0, 0, false
	}
	return idle, task + idle, true
}

// spCorrelationOracle is the ADR 0008 decision table written as a lookup, independently of
// CorrelateUtilization's branch order: deep means at least 51 queued, low means under 60%
// busy, high idle means an idle share strictly above two-fifths (integer cross-multiplied).
func spCorrelationOracle(depth int, pct float64, task, idle int64) (UtilizationCorrelationKind, bool) {
	deep := depth >= 51
	low := pct < 60
	num, den, ok := spIdleShare(task, idle)
	highIdle := ok && 5*num > 2*den
	switch {
	case !low && deep:
		return UtilizationCorrelationStaffingGapConfirmed, true
	case low && highIdle && deep:
		return UtilizationCorrelationClaimFlowProblem, true
	case low && highIdle && !deep:
		return UtilizationCorrelationStarvation, true
	}
	return "", false
}

var spIdleShareText = regexp.MustCompile(`idle share (\S+)%\)`)

// TestCorrelateUtilizationMatchesTheDecisionTableProp: for any queue depth and observed
// utilization (drawn on and around every threshold: 50/51 queued, 60% busy, an idle share of
// exactly two-fifths) the correlation is the reference decision table's (nil when it names
// nothing, never a zero kind), and its rationale quotes the observed utilization, the task
// type, the window and the idle share as a whole percent of idle / (task + idle).
func TestCorrelateUtilizationMatchesTheDecisionTableProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		depth := rapid.OneOf(rapid.SampledFrom([]int{0, 49, 50, 51, 52}), rapid.IntRange(0, 500)).Draw(t, "depth")
		pct := rapid.OneOf(rapid.SampledFrom([]float64{0, 59.99, 60, 60.01, 100}), rapid.Float64Range(0, 100)).Draw(t, "pct")
		task := rapid.OneOf(rapid.SampledFrom([]int64{0, 3, 2}), rapid.Int64Range(-5, 100000)).Draw(t, "task")
		idle := rapid.OneOf(rapid.SampledFrom([]int64{0, 2, 3}), rapid.Int64Range(-5, 100000)).Draw(t, "idle")
		util := &UtilizationSignal{TaskType: rapid.SampledFrom([]string{"PICK", "PACK"}).Draw(t, "taskType"), WindowSeconds: rapid.Int64Range(1, 7200).Draw(t, "window"),
			TaskSeconds: task, IdleSeconds: idle, UtilizationPct: &pct}
		got := CorrelateUtilization(depth, util)
		want, fires := spCorrelationOracle(depth, pct, task, idle)
		if !fires {
			if got != nil {
				t.Fatalf("depth %d, %.4f%%, task %d idle %d: want no correlation, got %+v", depth, pct, task, idle, got)
			}
			return
		}
		if got == nil || got.Kind != want {
			t.Fatalf("depth %d, %.4f%%, task %d idle %d: want %s, got %+v", depth, pct, task, idle, want, got)
		}
		spCheckRationale(t, got.Rationale, want, depth, util)
	})
}

// spCheckRationale: the rationale quotes the observed utilization, the task type, the window,
// the queue depth (for the two problem outcomes) and the idle share as a whole percent.
func spCheckRationale(t *rapid.T, rationale string, kind UtilizationCorrelationKind, depth int, util *UtilizationSignal) {
	for _, part := range []string{fmt.Sprintf("%.1f%%", *util.UtilizationPct), util.TaskType, fmt.Sprintf("%ds", util.WindowSeconds)} {
		if !strings.Contains(rationale, part) {
			t.Fatalf("rationale %q does not quote %q", rationale, part)
		}
	}
	if kind != UtilizationCorrelationStaffingGapConfirmed && !strings.Contains(rationale, fmt.Sprintf("queue depth %d ", depth)) {
		t.Fatalf("rationale %q does not quote the queue depth %d", rationale, depth)
	}
	m := spIdleShareText.FindStringSubmatch(rationale)
	if m == nil {
		t.Fatalf("rationale %q quotes no idle share", rationale)
	}
	quoted, err := strconv.ParseFloat(m[1], 64)
	num, den, ok := spIdleShare(util.TaskSeconds, util.IdleSeconds)
	share := 0.0
	if ok {
		share = float64(num) * 100 / float64(den)
	}
	if err != nil || math.IsNaN(quoted) || math.Abs(quoted-share) > 0.5+1e-9 {
		t.Fatalf("rationale %q quotes idle share %q, want %.0f%% (task %d idle %d)", rationale, m[1], share, util.TaskSeconds, util.IdleSeconds)
	}
}

// TestCorrelateUtilizationNeedsAnObservationProp: no signal, or a signal that observed
// nothing (nil utilization, never read as 0%), correlates nothing whatever the queue.
func TestCorrelateUtilizationNeedsAnObservationProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		depth := rapid.IntRange(0, 500).Draw(t, "depth")
		if got := CorrelateUtilization(depth, nil); got != nil {
			t.Fatalf("nil signal correlated %+v", got)
		}
		unobserved := &UtilizationSignal{TaskType: "PICK", TaskSeconds: rapid.Int64Range(0, 100).Draw(t, "task"), IdleSeconds: rapid.Int64Range(0, 100).Draw(t, "idle")}
		if got := CorrelateUtilization(depth, unobserved); got != nil {
			t.Fatalf("an unobserved window correlated %+v", got)
		}
	})
}

// spSeverityOrder is the reference ranking, least to most severe.
var spSeverityOrder = []SignalSeverity{SeverityNormal, SeverityWarning, SeverityCritical}

func spIndex(s SignalSeverity) int {
	for i, o := range spSeverityOrder {
		if o == s {
			return i
		}
	}
	return 0
}

// TestServiceSignalSeverityIsTheWorstOfItsSignalsProp: a service's severity is the most
// severe of its error-rate and latency severities, raised to at least warning by any recent
// error log line (and only by one: zero lines raise nothing).
func TestServiceSignalSeverityIsTheWorstOfItsSignalsProp(t *testing.T) {
	sev := rapid.SampledFrom(spSeverityOrder)
	rapid.Check(t, func(t *rapid.T) {
		s := ServiceSignal{ErrorRateSev: sev.Draw(t, "errorRate"), LatencyP99Sev: sev.Draw(t, "latency"),
			RecentErrorLogs: rapid.OneOf(rapid.SampledFrom([]int{0, 1}), rapid.IntRange(-1, 50)).Draw(t, "logs")}
		want := max(spIndex(s.ErrorRateSev), spIndex(s.LatencyP99Sev))
		if s.RecentErrorLogs >= 1 {
			want = max(want, spIndex(SeverityWarning))
		}
		if got := s.Severity(); got != spSeverityOrder[want] {
			t.Fatalf("%+v: severity %s, want %s", s, got, spSeverityOrder[want])
		}
	})
}
