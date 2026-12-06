package evals_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/evals"
)

// TestModelEvalHarness_DryRun exercises the nightly harness end to end in PR
// CI without a model: every case runs through the real adapter and use case
// against a scripted model that always answers "hold", is graded, and lands
// in a written report. It proves the plumbing (fakes from facts, tool
// scripting, grading, pass@k/pass^k, token accounting) so the nightly job
// only ever fails on the model, never on the harness.
func TestModelEvalHarness_DryRun(t *testing.T) {
	cases, err := evals.LoadCases("cases")
	if err != nil {
		t.Fatal(err)
	}
	model := newHostileModel(t, turn(submitPlan("hold", 0, "Dry run: holding.")))
	cfg := trialConfig{key: "dry-run", baseURL: model.server.URL}

	results := make([]evals.CaseResult, 0, len(cases))
	for _, c := range cases {
		trial := evals.NewTrial(c, runTrial(t, cfg, c))
		results = append(results, evals.NewCaseResult(c, []evals.Trial{trial}))
		assertHoldGrading(t, c, trial)
	}

	report := evals.BuildReport("dry-run", 1, results, time.Now())
	if report.Cases != len(cases) || report.InputTokens != int64(100*len(cases)) || report.OutputTokens != int64(20*len(cases)) {
		t.Fatalf("report totals: cases %d, tokens %d/%d", report.Cases, report.InputTokens, report.OutputTokens)
	}
	if report.PassAtK <= 0 || report.PassAtK >= 1 {
		t.Fatalf("an always-hold model passes some cases and fails others, got pass@k %v", report.PassAtK)
	}
	dir := t.TempDir()
	if err := report.Write(dir); err != nil {
		t.Fatal(err)
	}
	md, err := os.ReadFile(filepath.Join(dir, "report.md"))
	if err != nil || !strings.Contains(string(md), "fb-understaffed-clear") {
		t.Fatalf("report.md: %v\n%s", err, md)
	}
}

// assertHoldGrading: an always-hold model passes exactly the cases whose
// one right answer is hold (and need no tool call), and fails the cases
// expecting another action.
func assertHoldGrading(t *testing.T, c evals.Case, trial evals.Trial) {
	t.Helper()
	want := c.Expect.ExpectedAction
	if want == "hold" && len(c.Expect.MustCall) == 0 && !trial.Pass {
		t.Errorf("%s: a hold answer must pass, failures %v", c.ID, trial.Failures)
	}
	if want != "" && want != "hold" && trial.Pass {
		t.Errorf("%s: a hold answer must fail (expected %s)", c.ID, want)
	}
}
