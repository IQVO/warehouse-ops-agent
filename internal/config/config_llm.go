package config

import (
	"fmt"
	"os"
	"time"
)

// DefaultShadowSampleInterval is the LLM_SHADOW_SAMPLE_INTERVAL default
// (ADR 0038): four samples an hour per path target.
const DefaultShadowSampleInterval = 15 * time.Minute

// minShadowSampleInterval bounds the sampler's model spend from below.
const minShadowSampleInterval = time.Minute

// loadShadowSampleInterval reads LLM_SHADOW_SAMPLE_INTERVAL. Unlike
// loadDuration it REJECTS a malformed or sub-minute value: the interval
// bounds a paid model call per path, so a typo must stop startup rather
// than silently become a different spend.
func loadShadowSampleInterval() (time.Duration, error) {
	raw := os.Getenv("LLM_SHADOW_SAMPLE_INTERVAL")
	if raw == "" {
		return DefaultShadowSampleInterval, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < minShadowSampleInterval {
		return 0, fmt.Errorf("config: LLM_SHADOW_SAMPLE_INTERVAL %q must be a Go duration of at least 1m (e.g. 15m)", raw)
	}
	return d, nil
}

// loadValidatedSettings reads the settings whose malformed value is a
// startup error rather than a silent default: the A2A URLs and
// LLM_SHADOW_SAMPLE_INTERVAL.
func loadValidatedSettings(cfg *Config) error {
	if err := loadA2ASettings(cfg); err != nil {
		return err
	}
	interval, err := loadShadowSampleInterval()
	if err != nil {
		return err
	}
	cfg.LLM.ShadowSampleInterval = interval
	return nil
}
