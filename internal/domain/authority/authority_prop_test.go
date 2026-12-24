package authority

import (
	"testing"

	"pgregory.net/rapid"
)

// TestValidIsExactlyTheFourLevelsProp: Valid is a closed set: L1..L4 are levels, and every
// other string (an L5, a lowercase spelling, padding, the empty string) is not.
func TestValidIsExactlyTheFourLevelsProp(t *testing.T) {
	levels := map[string]bool{"L1": true, "L2": true, "L3": true, "L4": true}
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.OneOf(
			rapid.SampledFrom([]string{L1, L2, L3, L4, "L0", "L5", "l1", " L1", "L1 ", "", "L"}),
			rapid.StringMatching(`L[0-9]{1,2}`),
			rapid.String(),
		).Draw(t, "level")
		if Valid(s) != levels[s] {
			t.Fatalf("Valid(%q) = %v, want %v", s, Valid(s), levels[s])
		}
	})
}
