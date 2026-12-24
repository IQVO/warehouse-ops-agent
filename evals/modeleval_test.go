//go:build modeleval

package evals_test

import (
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/claudioed/warehouse-ops-agent/evals"
)

// Nightly knobs (model-evals.yml sets none of them; the defaults are the run).
const (
	defaultTrials      = 3
	defaultMinPassHatK = 0.8
	defaultOutDir      = "out"
)

// TestModelEval runs every case in evals/cases k times against the REAL
// Messages API through the REAL anthropic adapter and flow-balance use case
// (LLM_MODE=on), grades each trial deterministically and writes
// report.json + report.md (pass@k, pass^k, tokens, estimated cost).
//
// ANTHROPIC_API_KEY is the one sanctioned environment gate: without it the
// test FAILS, it never skips. It fails too when the overall pass^k drops
// below MODEL_EVALS_MIN_PASS_HAT_K (default 0.8), after writing the report.
func TestModelEval(t *testing.T) {
	key := os.Getenv("ANTHROPIC_API_KEY")
	if key == "" {
		t.Fatal("ANTHROPIC_API_KEY is not set: the model evaluation calls the real Anthropic Messages API and cannot run without a key. " +
			"Locally: export ANTHROPIC_API_KEY and run `make model-evals`. In CI: add the repository secret ANTHROPIC_API_KEY (model-evals.yml).")
	}
	cases, err := evals.LoadCases("cases")
	if err != nil {
		t.Fatal(err)
	}
	k := envInt(t, "MODEL_EVALS_TRIALS", defaultTrials)
	model := os.Getenv("LLM_MODEL")

	var mu sync.Mutex
	results := make([]evals.CaseResult, 0, len(cases))
	t.Run("cases", func(t *testing.T) {
		for _, c := range cases {
			t.Run(c.ID, func(t *testing.T) {
				t.Parallel()
				trials := make([]evals.Trial, 0, k)
				for i := 0; i < k; i++ {
					trial := evals.NewTrial(c, runTrial(t, trialConfig{key: key, model: model, baseURL: os.Getenv("LLM_BASE_URL")}, c))
					t.Logf("trial %d: pass=%t action=%s heads=%d source=%s calls=%v failures=%v", i+1, trial.Pass, trial.Action, trial.Heads, trial.Source, trial.Calls, trial.Failures)
					trials = append(trials, trial)
				}
				mu.Lock()
				results = append(results, evals.NewCaseResult(c, trials))
				mu.Unlock()
			})
		}
	})

	if model == "" {
		model = "default (claude-sonnet-4-5)"
	}
	report := evals.BuildReport(model, k, sortResults(results, cases), time.Now())
	dir := os.Getenv("MODEL_EVALS_OUT")
	if dir == "" {
		dir = defaultOutDir
	}
	if err := report.Write(dir); err != nil {
		t.Fatal(err)
	}
	t.Logf("\n%s", report.Markdown())
	if minimum := envFloat(t, "MODEL_EVALS_MIN_PASS_HAT_K", defaultMinPassHatK); report.PassHatK < minimum {
		t.Fatalf("overall pass^%d %.2f is below the %.2f floor (report in %s)", k, report.PassHatK, minimum, dir)
	}
}

// sortResults restores the case order (parallel subtests finish in any order).
func sortResults(results []evals.CaseResult, cases []evals.Case) []evals.CaseResult {
	byID := map[string]evals.CaseResult{}
	for _, r := range results {
		byID[r.ID] = r
	}
	out := make([]evals.CaseResult, 0, len(results))
	for _, c := range cases {
		if r, ok := byID[c.ID]; ok {
			out = append(out, r)
		}
	}
	return out
}

func envInt(t *testing.T, name string, def int) int {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 {
		t.Fatalf("%s=%q is not a positive integer", name, raw)
	}
	return v
}

func envFloat(t *testing.T, name string, def float64) float64 {
	t.Helper()
	raw := os.Getenv(name)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 || v > 1 {
		t.Fatalf("%s=%q is not a number in [0,1]", name, raw)
	}
	return v
}
