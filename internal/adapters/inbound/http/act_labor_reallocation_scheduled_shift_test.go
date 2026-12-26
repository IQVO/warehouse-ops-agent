package http_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The optional scheduledShiftId next to the legacy shiftId on the labor-reallocation
// proposals route (ADR 0041). Rules pinned here: carried when sent; OMITTED
// (never null, never "") when not sent; a legacy-only exchange is byte-identical
// to what the route answered before the field existed; a malformed value is the
// route's usual 400 and mints no token; and the staffing reads that go to
// workforce-management are the same with or without it.

const (
	scheduledShiftV7           = "0194f3c2-7b1a-7c3e-8a5d-1234567890ab"
	reallocLegacyGolden        = "labor_reallocation_proposals_legacy.golden.json"
	reallocProposeWithSchedule = `{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":"` + scheduledShiftV7 + `","toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`
)

var volatileProposalFields = regexp.MustCompile(`"(token|proposalId)":"[^"]*"`)

// maskVolatile replaces the per-call token and proposal id (random nonce) so the
// rest of the body can be compared byte for byte.
func maskVolatile(body string) string {
	return volatileProposalFields.ReplaceAllString(body, `"$1":"<$1>"`)
}

func TestReallocationProposeLegacyOnlyBodyIsByteIdenticalToBefore(t *testing.T) {
	rec := newReallocRig(t).postJSON(reallocProposePath, reallocPropose)
	if rec.Code != http.StatusOK {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	assertGolden(t, reallocLegacyGolden, maskVolatile(rec.Body.String()))
}

func TestReallocationProposeCarriesTheScheduledShiftIdNextToShiftId(t *testing.T) {
	rig := newReallocRig(t)
	rec := rig.postJSON(reallocProposePath, reallocProposeWithSchedule)
	if rec.Code != http.StatusOK {
		t.Fatalf("propose = %d %s", rec.Code, rec.Body)
	}
	// Additive: the legacy body with exactly one more member, right after shiftId.
	want := strings.Replace(readGoldenForTest(t, reallocLegacyGolden), `"shiftId":"S1",`, `"shiftId":"S1","scheduledShiftId":"`+scheduledShiftV7+`",`, 1)
	if got := maskVolatile(rec.Body.String()); got != want {
		t.Fatalf("body with the new field\n got: %s\nwant: %s", got, want)
	}
	var out struct {
		ShiftId          string `json:"shiftId"`
		ScheduledShiftId string `json:"scheduledShiftId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.ShiftId != "S1" || out.ScheduledShiftId != scheduledShiftV7 {
		t.Fatalf("shift ids = %+v (%v)", out, err)
	}
}

func TestReallocationProposeOmitsAnAbsentScheduledShiftIdNeverNullNeverEmpty(t *testing.T) {
	for name, body := range map[string]string{
		"key missing":   reallocPropose,
		"empty string":  `{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":"","toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`,
		"explicit null": `{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":null,"toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			rec := newReallocRig(t).postJSON(reallocProposePath, body)
			if rec.Code != http.StatusOK {
				t.Fatalf("propose = %d %s", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "scheduledShiftId") {
				t.Fatalf("an absent scheduledShiftId must be omitted, got %s", rec.Body)
			}
		})
	}
}

func TestReallocationProposeRefusesAMalformedScheduledShiftId(t *testing.T) {
	for name, v := range map[string]string{
		"blank":        `"   "`,
		"padded":       `" ` + scheduledShiftV7 + `"`,
		"newline":      `"0194\nf3c2"`,
		"over 128":     `"` + strings.Repeat("x", 129) + `"`,
		"not a string": `7`,
		"an object":    `{"id":"x"}`,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newReallocRig(t)
			rec := rig.postJSON(reallocProposePath, `{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":`+v+`,"toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d %s, want 400", rec.Code, rec.Body)
			}
			if strings.Contains(rec.Body.String(), "token") || rig.assigner.calls.Load() != 0 {
				t.Fatalf("a refused proposal leaked a token or wrote: %s", rec.Body)
			}
		})
	}
}

func readGoldenForTest(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// askedStaffing records the arguments of every staffing read.
type askedStaffing struct {
	inner *reallocStaffing
	asked []string
}

func (a *askedStaffing) GetStaffingGapForSite(ctx context.Context, siteCode, shiftId, pathId string) (ports.StaffingGap, error) {
	a.asked = append(a.asked, siteCode+"/"+shiftId+"/"+pathId)
	return a.inner.GetStaffingGapForSite(ctx, siteCode, shiftId, pathId)
}

func TestReallocationProposeAsksWorkforceManagementTheSameWithOrWithoutTheNewId(t *testing.T) {
	asked := func(body string) []string {
		spy := &askedStaffing{}
		rig := newReallocRigWith(t, func(st *reallocStaffing) ports.StaffingGapBySiteClient {
			spy.inner = st
			return spy
		})
		if rec := rig.postJSON(reallocProposePath, body); rec.Code != http.StatusOK {
			t.Fatalf("propose = %d %s", rec.Code, rec.Body)
		}
		return spy.asked
	}
	legacy, withNew := asked(reallocPropose), asked(reallocProposeWithSchedule)
	if len(legacy) == 0 || strings.Join(legacy, ",") != strings.Join(withNew, ",") {
		t.Fatalf("staffing reads %v with the new id, %v without it", withNew, legacy)
	}
	for _, a := range withNew {
		if strings.Contains(a, scheduledShiftV7) {
			t.Fatalf("a staffing read carried the scheduled shift id: %s", a)
		}
	}
}

func TestReallocationProposeEchoIsByteExactForMixedCaseAndMultibyteIds(t *testing.T) {
	for _, id := range []string{"Sched-AbC_123.Z/x", "Ünï-Çödé-é", "日本-シフト-😀"} {
		body := `{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":` + mustJSONString(t, id) + `,"toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`
		rec := newReallocRig(t).postJSON(reallocProposePath, body)
		var out struct {
			ScheduledShiftId string `json:"scheduledShiftId"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); rec.Code != http.StatusOK || err != nil || out.ScheduledShiftId != id {
			t.Fatalf("echo = %q (status %d, %v), want %q", out.ScheduledShiftId, rec.Code, err, id)
		}
	}
}

func mustJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The name here is camelCase only (ADR 0041): the fleet's snake_case spelling
// is another contract's, and this route refuses unknown members.
func TestReallocationProposeRefusesTheSnakeCaseSpelling(t *testing.T) {
	rig := newReallocRig(t)
	rec := rig.postJSON(reallocProposePath, `{"siteCode":"WH1","shiftId":"S1","scheduled_shift_id":"`+scheduledShiftV7+`","toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "unknown field") {
		t.Fatalf("status = %d %s, want 400 naming an unknown field", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "token") || rig.assigner.calls.Load() != 0 {
		t.Fatalf("a refused proposal leaked a token or wrote: %s", rec.Body)
	}
}

// The Idempotency-Key fingerprint is the raw body hash (ADR 0030): omitting the
// member, sending "" and sending null answer alike but are three different
// requests under one key.
func TestReallocationProposeFingerprintIsByteLevelForTheScheduledShiftId(t *testing.T) {
	bodies := []string{
		reallocPropose,
		`{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":"","toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`,
		`{"siteCode":"WH1","shiftId":"S1","scheduledShiftId":null,"toPathId":"pack","candidates":[{"associateId":"a1","fromPathId":"pick"}]}`,
	}
	rig := newReallocRig(t)
	key := freshKey()
	if rec := rig.postKeyed(reallocProposePath, "application/json", key, bodies[0]); rec.Code != http.StatusOK {
		t.Fatalf("first = %d %s", rec.Code, rec.Body)
	}
	for _, b := range bodies[1:] {
		rec := rig.postKeyed(reallocProposePath, "application/json", key, b)
		if rec.Code != http.StatusConflict || problemType(t, rec) != problemBase+"idempotency-key-reused" {
			t.Fatalf("same key, another spelling of absent = %d %s, want 409 idempotency-key-reused", rec.Code, rec.Body)
		}
	}
}
