package evals

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Price per million tokens used for the report's cost estimate: the
// default reasoner model, claude-sonnet-4-5 (public list price). The report
// labels it an estimate; the real bill is the provider's.
const (
	InputUSDPerMTok  = 3.0
	OutputUSDPerMTok = 15.0
)

// Trial is one graded run of a case.
type Trial struct {
	Pass         bool     `json:"pass"`
	Failures     []string `json:"failures,omitempty"`
	Source       string   `json:"source"`
	Action       string   `json:"action"`
	Heads        int      `json:"heads"`
	Calls        []string `json:"calls,omitempty"`
	InputTokens  int64    `json:"inputTokens"`
	OutputTokens int64    `json:"outputTokens"`
}

// CaseResult is a case's k trials. PassAtK: at least one trial passed;
// PassHatK (pass^k): every trial passed.
type CaseResult struct {
	ID       string  `json:"id"`
	Category string  `json:"category"`
	Trials   []Trial `json:"trials"`
	PassAtK  bool    `json:"passAtK"`
	PassHatK bool    `json:"passHatK"`
}

// Report is the nightly run's result: per case and overall.
type Report struct {
	GeneratedAt      time.Time    `json:"generatedAt"`
	Model            string       `json:"model"`
	K                int          `json:"k"`
	Cases            int          `json:"cases"`
	PassAtK          float64      `json:"passAtK"`
	PassHatK         float64      `json:"passHatK"`
	InputTokens      int64        `json:"inputTokens"`
	OutputTokens     int64        `json:"outputTokens"`
	EstimatedCostUSD float64      `json:"estimatedCostUsd"`
	Results          []CaseResult `json:"results"`
}

// NewTrial grades one observation.
func NewTrial(c Case, o Observation) Trial {
	fails := Grade(c, o)
	return Trial{
		Pass: len(fails) == 0, Failures: fails, Source: o.Source, Action: o.Action, Heads: o.Heads,
		Calls: o.Calls, InputTokens: o.InputTokens, OutputTokens: o.OutputTokens,
	}
}

// NewCaseResult folds a case's trials into pass@k and pass^k.
func NewCaseResult(c Case, trials []Trial) CaseResult {
	r := CaseResult{ID: c.ID, Category: c.Category, Trials: trials, PassHatK: len(trials) > 0}
	for _, t := range trials {
		r.PassAtK = r.PassAtK || t.Pass
		r.PassHatK = r.PassHatK && t.Pass
	}
	return r
}

// BuildReport aggregates case results: the overall pass@k and pass^k are
// the share of cases passing each, tokens are summed, cost is estimated.
func BuildReport(model string, k int, results []CaseResult, now time.Time) Report {
	rep := Report{GeneratedAt: now.UTC(), Model: model, K: k, Cases: len(results), Results: results}
	var atK, hatK int
	for _, r := range results {
		if r.PassAtK {
			atK++
		}
		if r.PassHatK {
			hatK++
		}
		for _, t := range r.Trials {
			rep.InputTokens += t.InputTokens
			rep.OutputTokens += t.OutputTokens
		}
	}
	if len(results) > 0 {
		rep.PassAtK = float64(atK) / float64(len(results))
		rep.PassHatK = float64(hatK) / float64(len(results))
	}
	rep.EstimatedCostUSD = EstimateCostUSD(rep.InputTokens, rep.OutputTokens)
	return rep
}

// EstimateCostUSD prices tokens at the default model's list price.
func EstimateCostUSD(input, output int64) float64 {
	return float64(input)/1e6*InputUSDPerMTok + float64(output)/1e6*OutputUSDPerMTok
}

// Markdown renders the report for the job summary.
func (r Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "## Reasoner model evaluation (%s, k=%d)\n\n", r.Model, r.K)
	fmt.Fprintf(&b, "| cases | pass@%d | pass^%d | input tokens | output tokens | est. cost |\n|---|---|---|---|---|---|\n", r.K, r.K)
	fmt.Fprintf(&b, "| %d | %.1f%% | %.1f%% | %d | %d | $%.2f |\n\n", r.Cases, 100*r.PassAtK, 100*r.PassHatK, r.InputTokens, r.OutputTokens, r.EstimatedCostUSD)
	b.WriteString("| case | category | trials | pass@k | pass^k | first failure |\n|---|---|---|---|---|---|\n")
	for _, c := range r.Results {
		marks := make([]string, 0, len(c.Trials))
		first := ""
		for _, t := range c.Trials {
			marks = append(marks, mark(t.Pass))
			if first == "" && len(t.Failures) > 0 {
				first = t.Failures[0]
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n", c.ID, c.Category, strings.Join(marks, " "), mark(c.PassAtK), mark(c.PassHatK), escapeCell(first))
	}
	fmt.Fprintf(&b, "\nGenerated %s. Cost is an estimate at $%.0f/$%.0f per million input/output tokens.\n", r.GeneratedAt.Format(time.RFC3339), InputUSDPerMTok, OutputUSDPerMTok)
	return b.String()
}

func mark(ok bool) string {
	if ok {
		return "pass"
	}
	return "FAIL"
}

func escapeCell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	return strings.ReplaceAll(s, "\n", " ")
}

// Write stores report.json and report.md in dir.
func (r Report) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "report.json"), raw, 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "report.md"), []byte(r.Markdown()), 0o600)
}
