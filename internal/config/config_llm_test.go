package config

import (
	"testing"
	"time"
)

// LLM_SHADOW_SAMPLE_INTERVAL (ADR 0038): unset is the 15m default.
func TestLoad_ShadowSampleInterval_UnsetIsFifteenMinutes(t *testing.T) {
	t.Setenv("LLM_SHADOW_SAMPLE_INTERVAL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LLM.ShadowSampleInterval != 15*time.Minute {
		t.Fatalf("ShadowSampleInterval = %s, want 15m", cfg.LLM.ShadowSampleInterval)
	}
}

func TestLoad_ShadowSampleInterval_ReadsAValidDuration(t *testing.T) {
	for raw, want := range map[string]time.Duration{"1m": time.Minute, "90s": 90 * time.Second, "2h": 2 * time.Hour} {
		t.Setenv("LLM_SHADOW_SAMPLE_INTERVAL", raw)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("LLM_SHADOW_SAMPLE_INTERVAL=%q: %v", raw, err)
		}
		if cfg.LLM.ShadowSampleInterval != want {
			t.Fatalf("LLM_SHADOW_SAMPLE_INTERVAL=%q: got %s, want %s", raw, cfg.LLM.ShadowSampleInterval, want)
		}
	}
}

// A malformed or sub-minute interval stops startup: it bounds a paid
// model call per path, so it is rejected, never defaulted.
func TestLoad_ShadowSampleInterval_BelowOneMinuteOrMalformedIsAStartupError(t *testing.T) {
	for _, bad := range []string{"59s", "0", "-5m", "fifteen", "15"} {
		t.Setenv("LLM_SHADOW_SAMPLE_INTERVAL", bad)
		if _, err := Load(); err == nil {
			t.Errorf("LLM_SHADOW_SAMPLE_INTERVAL=%q: Load succeeded, want an error", bad)
		}
	}
}
