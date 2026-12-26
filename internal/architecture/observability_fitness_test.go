package architecture

import (
	"os"
	"regexp"
	"testing"
)

// spanErrorTextRE matches a span status or event built from an error's text,
// which can quote prompts, model answers and upstream responses (ADR 0042).
var spanErrorTextRE = regexp.MustCompile(`SetStatus\([^\n]*\.Error\(\)|RecordError\(`)

func TestSpansNeverCarryErrorText(t *testing.T) {
	for _, root := range []string{"..", "../../cmd"} {
		for _, path := range goFilesUnder(t, root) {
			src, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if m := spanErrorTextRE.Find(src); m != nil {
				t.Errorf("%s: %s: use errdesc.Describe", path, m)
			}
		}
	}
}
