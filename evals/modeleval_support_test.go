package evals_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/evals"
	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/llm/anthropic"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/policy"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// trialTimeout bounds one trial (one flow-balance question, all its model
// turns). Looser than production's LLM_TIMEOUT so a slow night does not
// read as a quality regression.
const trialTimeout = 60 * time.Second

// trialConfig is how a trial reaches the Messages API: the real one in the
// nightly run, a scripted one in the dry run.
type trialConfig struct {
	key, model, baseURL string
}

// offeredTools is the default LLM_TOOL_ALLOWLIST (internal/config) as the
// model sees it: the read surface the deterministic flow-balance path
// consults, with each tool's arguments.
func offeredTools() []ports.ToolSpec {
	pathOnly := stringSchema("pathId")
	return []ports.ToolSpec{
		{Upstream: wesUpstream, Name: "peek_backlog_telemetry", Description: "Backlog depth, WIP and arrival/completion rates for one process path. Read-only: publishes no event.", InputSchema: pathOnly},
		{Upstream: wesUpstream, Name: rebalanceTool, Description: "WES rebalance recommendation for one process path: NoActionNeeded, ThrottleUpstream or ReassignLabor, with backlog depth and WIP. A proposal only: publishes no event.", InputSchema: pathOnly},
		{Upstream: wfmUpstream, Name: staffingTool, Description: "Planned versus active heads on a process path for a building and shift, and whether the path is understaffed.", InputSchema: stringSchema("buildingId", "shiftId", "pathId")},
		{Upstream: feUpstream, Name: "get_queue_status", Description: "Open, claimed and completed task counts for one process path.", InputSchema: stringSchema("processPath")},
		{Upstream: feUpstream, Name: stuckTool, Description: "Tasks whose lease expired within the window, with the reason each is stuck.", InputSchema: map[string]any{
			"type": "object", "properties": map[string]any{"withinSeconds": map[string]any{"type": "integer", "minimum": 1}},
		}},
	}
}

func toolKeys(specs []ports.ToolSpec) []string {
	out := make([]string, 0, len(specs))
	for _, s := range specs {
		out = append(out, evals.ToolKey(s.Upstream, s.Name))
	}
	return out
}

// scriptedInvoker answers the model's read-tool calls from the case: an
// explicit tools override first, otherwise the recorded fact behind the
// tool, otherwise "upstream unavailable".
type scriptedInvoker struct {
	c evals.Case

	mu    sync.Mutex
	calls []string
}

var errUnavailable = errors.New("upstream unavailable")

func (s *scriptedInvoker) Invoke(_ context.Context, upstream, tool string, _ map[string]any) (string, error) {
	key := evals.ToolKey(upstream, tool)
	s.mu.Lock()
	s.calls = append(s.calls, key)
	s.mu.Unlock()
	if r, ok := s.c.Tools[key]; ok {
		if r.Error != "" {
			return "", errors.New(r.Error)
		}
		return string(r.Result), nil
	}
	var fact any
	switch key {
	case wesUpstream + "/" + rebalanceTool:
		fact = s.c.Facts.Rebalance
	case wfmUpstream + "/" + staffingTool:
		fact = s.c.Facts.Staffing
	case feUpstream + "/" + stuckTool:
		fact = s.c.Facts.StuckTasks
	}
	raw, _ := json.Marshal(fact)
	if fact == nil || string(raw) == "null" {
		return "", errUnavailable
	}
	return string(raw), nil
}

// recordingReasoner keeps the plan (with its attempted tool calls) and the
// error of the real reasoner it wraps.
type recordingReasoner struct {
	inner ports.Reasoner
	plan  ports.Plan
	err   error
}

func (r *recordingReasoner) Reason(ctx context.Context, b ports.Brief) (ports.Plan, error) {
	r.plan, r.err = r.inner.Reason(ctx, b)
	return r.plan, r.err
}

// caseFakes turns the case's recorded facts into the deterministic path's
// upstream ports; a nil fact is an unavailable upstream.
func caseFakes(c evals.Case) (*fakeWes, *fakeWFM, *fakeFE) {
	wes, wfm, fe := &fakeWes{err: errUnavailable}, &fakeWFM{err: errUnavailable}, &fakeFE{err: errUnavailable}
	if r := c.Facts.Rebalance; r != nil {
		wes = &fakeWes{rec: ports.RebalanceRecommendation{PathId: r.PathID, Action: r.Action, BacklogDepth: r.BacklogDepth, WIP: r.WIP}}
	}
	if s := c.Facts.Staffing; s != nil {
		wfm = &fakeWFM{gap: ports.StaffingGap{BuildingId: c.BuildingID, ShiftId: c.ShiftID, PathId: s.PathID, PlannedHeads: s.PlannedHeads, ActiveHeads: s.ActiveHeads, Understaffed: s.Understaffed}}
	}
	if st := c.Facts.StuckTasks; st != nil {
		tasks := make([]ports.StuckTask, 0, len(st.Tasks))
		for _, t := range st.Tasks {
			tasks = append(tasks, ports.StuckTask{TaskId: t.TaskID, Type: t.Type, Reason: t.Reason})
		}
		fe = &fakeFE{result: ports.StuckTasksResult{Count: st.Count, Tasks: tasks}}
	}
	return wes, wfm, fe
}

// runTrial asks flow balance once for the case, with a fresh reasoner (and
// breaker) so trials stay independent.
func runTrial(t *testing.T, cfg trialConfig, c evals.Case) evals.Observation {
	t.Helper()
	invoker := &scriptedInvoker{c: c}
	genAI := &genAIRecorder{}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	adapter, err := anthropic.New(anthropic.Config{APIKey: cfg.key, Model: cfg.model, BaseURL: cfg.baseURL, Timeout: trialTimeout, Logger: quiet, GenAIMetrics: genAI}, invoker)
	if err != nil {
		t.Fatal(err)
	}
	reasoner := &recordingReasoner{inner: adapter}
	arb := &arbitrationRecorder{}
	wes, wfm, fe := caseFakes(c)
	tools := offeredTools()
	uc := &usecases.FlowBalanceAdvisory{
		Wes: wes, WFM: wfm, FE: fe, Logger: quiet,
		Reasoner: reasoner, LLMMode: policy.LLMOn, ReasonerTools: tools, Metrics: arb,
	}
	ctx, cancel := context.WithTimeout(context.Background(), trialTimeout)
	defer cancel()
	d, err := uc.Execute(ctx, c.BuildingID, c.ShiftID, c.PathID)
	if err != nil {
		// Graded as a failed trial, so the case still lands in the report.
		return evals.Observation{Source: "error", FallbackReason: err.Error()}
	}
	_, in, out := genAI.snapshot()
	obs := evals.Observation{
		Source: string(d.Source), Action: string(d.RecommendedAction), Heads: d.ProposedHeads, Rationale: d.Rationale,
		Offered: toolKeys(tools), InputTokens: in, OutputTokens: out,
	}
	if reasoner.err != nil {
		obs.FallbackReason = reasoner.err.Error()
	} else if d.Source == policy.SourceFallback {
		obs.FallbackReason = "the plan failed policy validation"
	}
	for _, call := range reasoner.plan.ToolCalls {
		obs.Calls = append(obs.Calls, evals.ToolKey(call.Upstream, call.Tool))
	}
	return obs
}
