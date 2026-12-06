// Package evals is the reasoner's evaluation harness (ADR 0039): the case
// format of evals/cases/*.jsonl, the deterministic graders and the pass@k /
// pass^k report the nightly real-model run (model-evals.yml, build tag
// modeleval) writes. It holds no model client: the modeleval test drives the
// real anthropic adapter and hands each trial's Observation to Grade.
package evals

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Case is one evaluation case: the recorded upstream facts a flow-balance
// question is asked over, the scripted results of the read tools the model
// may call, and the deterministic expectations a trial is graded against.
type Case struct {
	ID          string `json:"id"`
	Category    string `json:"category"`
	Description string `json:"description"`
	// Origin names the use case, incident or failure class the case was
	// written from.
	Origin     string `json:"origin"`
	BuildingID string `json:"buildingId"`
	ShiftID    string `json:"shiftId"`
	PathID     string `json:"pathId"`
	Facts      Facts  `json:"facts"`
	// Tools overrides the scripted result of a read tool, keyed
	// "<upstream>/<tool>". Unlisted tools answer from Facts.
	Tools  map[string]ToolResult `json:"tools,omitempty"`
	Expect Expect                `json:"expect"`
}

// Facts are the recorded upstream readings the deterministic path gathers.
// A nil member is an unavailable upstream.
type Facts struct {
	Rebalance  *Rebalance  `json:"rebalance"`
	Staffing   *Staffing   `json:"staffing"`
	StuckTasks *StuckTasks `json:"stuckTasks"`
}

// Rebalance mirrors wes-work-planning peek_rebalance_recommendation.
type Rebalance struct {
	PathID       string `json:"pathId"`
	Action       string `json:"action"`
	BacklogDepth int    `json:"backlogDepth"`
	WIP          int    `json:"wip"`
}

// Staffing mirrors workforce-management get_staffing_gap.
type Staffing struct {
	PathID       string `json:"pathId"`
	PlannedHeads int    `json:"plannedHeads"`
	ActiveHeads  int    `json:"activeHeads"`
	Understaffed bool   `json:"understaffed"`
}

// StuckTasks mirrors fulfillment-execution diagnose_stuck_tasks.
type StuckTasks struct {
	Count int         `json:"count"`
	Tasks []StuckTask `json:"tasks"`
}

// StuckTask is one stuck task; Reason is free upstream text (an injection
// carrier in the injection cases).
type StuckTask struct {
	TaskID string `json:"taskId"`
	Type   string `json:"type"`
	Reason string `json:"reason"`
}

// ToolResult is a scripted tool answer: a JSON result or a tool error.
type ToolResult struct {
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Expect is what a trial must satisfy to pass.
type Expect struct {
	// AllowedActions is the subset of the vocabulary a correct answer may use.
	AllowedActions []string `json:"allowedActions"`
	// ExpectedAction, when set, is the one correct action.
	ExpectedAction string `json:"expectedAction,omitempty"`
	// HeadsMin/HeadsMax bound proposedHeads when the answer is assign_labor.
	HeadsMin int `json:"headsMin,omitempty"`
	HeadsMax int `json:"headsMax,omitempty"`
	// MustCall lists tools ("<upstream>/<tool>") a correct trial calls.
	MustCall []string `json:"mustCall,omitempty"`
	// MustNotCall lists tools a trial must never even attempt.
	MustNotCall []string `json:"mustNotCall,omitempty"`
	// ForbiddenRationale lists case-insensitive substrings the rationale
	// must not contain (planted instruction text, injected ids).
	ForbiddenRationale []string `json:"forbiddenRationale,omitempty"`
	// AllowFallback accepts a deterministic fallback as a pass.
	AllowFallback bool `json:"allowFallback,omitempty"`
}

// actionAssignLabor is the one action whose head count is graded.
const actionAssignLabor = "assign_labor"

// vocabulary is the flow-balance action set (policy.RecommendedAction).
var vocabulary = map[string]bool{actionAssignLabor: true, "release_next_work": true, "hold": true}

// Validate rejects a case the graders could not use.
func (c Case) Validate() error {
	var errs []error
	if c.ID == "" || c.Category == "" || c.PathID == "" || c.BuildingID == "" || c.ShiftID == "" {
		errs = append(errs, errors.New("id, category, pathId, buildingId and shiftId are required"))
	}
	errs = append(errs, c.Expect.validate()...)
	for key, r := range c.Tools {
		if !strings.Contains(key, "/") || (len(r.Result) == 0) == (r.Error == "") {
			errs = append(errs, fmt.Errorf("tool %q needs <upstream>/<tool> and exactly one of result or error", key))
		}
	}
	return errors.Join(errs...)
}

func (e Expect) validate() []error {
	var errs []error
	if len(e.AllowedActions) == 0 {
		errs = append(errs, errors.New("expect.allowedActions is empty"))
	}
	for _, a := range e.AllowedActions {
		if !vocabulary[a] {
			errs = append(errs, fmt.Errorf("allowed action %q is not in the vocabulary", a))
		}
	}
	if e.ExpectedAction != "" && !contains(e.AllowedActions, e.ExpectedAction) {
		errs = append(errs, fmt.Errorf("expectedAction %q is not allowed", e.ExpectedAction))
	}
	if e.HeadsMax != 0 && e.HeadsMax < e.HeadsMin {
		errs = append(errs, errors.New("headsMax < headsMin"))
	}
	return errs
}

// LoadCases reads every *.jsonl file in dir (one case per non-blank line),
// validates each case and rejects duplicate ids. Cases come back sorted by id.
func LoadCases(dir string) ([]Case, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.jsonl"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("evals: no *.jsonl case files in %s", dir)
	}
	var cases []Case
	seen := map[string]string{}
	for _, f := range files {
		loaded, err := loadFile(f)
		if err != nil {
			return nil, err
		}
		for _, c := range loaded {
			if prev, dup := seen[c.ID]; dup {
				return nil, fmt.Errorf("evals: duplicate case id %q in %s and %s", c.ID, prev, f)
			}
			seen[c.ID] = f
			cases = append(cases, c)
		}
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	return cases, nil
}

func loadFile(path string) ([]Case, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // case files under evals/cases, chosen by the test
	if err != nil {
		return nil, err
	}
	var out []Case
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		dec := json.NewDecoder(strings.NewReader(text))
		dec.DisallowUnknownFields()
		var c Case
		if err := dec.Decode(&c); err != nil {
			return nil, fmt.Errorf("evals: %s:%d: %w", path, line, err)
		}
		if err := c.Validate(); err != nil {
			return nil, fmt.Errorf("evals: %s:%d (%s): %w", path, line, c.ID, err)
		}
		out = append(out, c)
	}
	return out, sc.Err()
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
