package approval

import "testing"

func TestUnpackSlotIsStrict(t *testing.T) {
	if _, _, v, ok := unpackSlot("2026-12-02T15:30:00Z/2026-12-02T16:30:00Z#7"); !ok || v != 7 {
		t.Fatalf("a well-formed slot must unpack: ok=%v v=%d", ok, v)
	}
	for name, bad := range map[string]string{
		"empty":            "",
		"no version":       "2026-12-02T15:30:00Z/2026-12-02T16:30:00Z",
		"no slash":         "2026-12-02T15:30:00Z#1",
		"bad start":        "tomorrow/2026-12-02T16:30:00Z#1",
		"bad end":          "2026-12-02T15:30:00Z/later#1",
		"end not after":    "2026-12-02T16:30:00Z/2026-12-02T15:30:00Z#1",
		"bad version":      "2026-12-02T15:30:00Z/2026-12-02T16:30:00Z#x",
		"negative version": "2026-12-02T15:30:00Z/2026-12-02T16:30:00Z#-1",
		"padded version":   "2026-12-02T15:30:00Z/2026-12-02T16:30:00Z#07",
	} {
		if _, _, _, ok := unpackSlot(bad); ok {
			t.Errorf("%s: unpacked %q, want a refusal", name, bad)
		}
	}
}
