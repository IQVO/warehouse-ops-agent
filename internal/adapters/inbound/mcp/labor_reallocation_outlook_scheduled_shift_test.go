package mcp_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	inboundmcp "github.com/claudioed/warehouse-ops-agent/internal/adapters/inbound/mcp"
	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
)

// The optional scheduledShiftId of labor_reallocation_outlook (ADR 0041):
// advertised as optional, echoed when sent, omitted (never null, never "") when
// not, and a legacy-only call answers exactly the members it always did.

const outlookScheduledShift = "0194f3c2-7b1a-7c3e-8a5d-1234567890ab"

func callOutlook(t *testing.T, extra map[string]any) (map[string]any, *sdk.CallToolResult) {
	t.Helper()
	var args map[string]any
	if err := json.Unmarshal([]byte(outlookArgs), &args); err != nil {
		t.Fatal(err)
	}
	for k, v := range extra {
		args[k] = v
	}
	res, err := connect(t, newOutlookServer(t, outlookGaps)).CallTool(context.Background(), &sdk.CallToolParams{Name: "labor_reallocation_outlook", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return out, res
}

func TestLaborReallocationOutlook_EchoesTheScheduledShiftIdBesideShiftId(t *testing.T) {
	out, res := callOutlook(t, map[string]any{"scheduledShiftId": outlookScheduledShift})
	if res.IsError || out["scheduledShiftId"] != outlookScheduledShift || out["shiftId"] != "S1" {
		t.Fatalf("answer = %v (error=%v)", out, res.IsError)
	}
}

func TestLaborReallocationOutlook_LegacyAnswerHasExactlyTheLegacyMembers(t *testing.T) {
	out, res := callOutlook(t, nil)
	if res.IsError {
		t.Fatalf("legacy call failed: %+v", res)
	}
	got := make([]string, 0, len(out))
	for k := range out {
		got = append(got, k)
	}
	want := map[string]bool{"siteCode": true, "shiftId": true, "target": true, "moves": true, "skipped": true, "advisory": true}
	if len(got) != len(want) {
		t.Fatalf("members = %v, want exactly %v", got, want)
	}
	for _, k := range got {
		if !want[k] {
			t.Fatalf("member %q is new on a legacy-only answer: %v", k, got)
		}
	}
}

func TestLaborReallocationOutlook_AnEmptyScheduledShiftIdIsAbsentNotEchoed(t *testing.T) {
	out, res := callOutlook(t, map[string]any{"scheduledShiftId": ""})
	if res.IsError {
		t.Fatalf("an empty optional id must be accepted as absent: %+v", res)
	}
	if _, present := out["scheduledShiftId"]; present {
		t.Fatalf("an absent scheduledShiftId must be omitted, got %v", out["scheduledShiftId"])
	}
}

func TestLaborReallocationOutlook_AMalformedScheduledShiftIdIsAToolError(t *testing.T) {
	for name, v := range map[string]any{
		"blank":    "  ",
		"newline":  "01\n94",
		"padded":   " " + outlookScheduledShift,
		"too long": strings.Repeat("x", 129),
	} {
		t.Run(name, func(t *testing.T) {
			args := map[string]any{"siteCode": "WH1", "shiftId": "S1", "scheduledShiftId": v, "toPathId": "pack",
				"candidates": []any{map[string]any{"associateId": "a1", "fromPathId": "pick"}}}
			res, err := connect(t, newOutlookServer(t, outlookGaps)).CallTool(context.Background(), &sdk.CallToolParams{Name: "labor_reallocation_outlook", Arguments: args})
			if err != nil || !res.IsError {
				t.Fatalf("want a tool error, got err=%v res=%+v", err, res)
			}
			if txt := toolErrorText(res); !strings.Contains(txt, "scheduledShiftId") {
				t.Fatalf("error text %q does not name scheduledShiftId", txt)
			}
		})
	}
}

func TestLaborReallocationOutlook_ScheduledShiftIdIsAdvertisedAsOptional(t *testing.T) {
	for _, tool := range listAllTools(t, inboundmcp.Deps{DailyBrief: &usecases.DailyBrief{}, LaborReallocationOutlook: mustOutlook(t)}) {
		if tool.Name != "labor_reallocation_outlook" {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		p, ok := schema.Properties["scheduledShiftId"]
		if !ok || !strings.Contains(p.Description, "optional") {
			t.Fatalf("scheduledShiftId = %+v, want an optional property with a description", p)
		}
		for _, r := range schema.Required {
			if r == "scheduledShiftId" {
				t.Fatal("scheduledShiftId must never be required")
			}
		}
		return
	}
	t.Fatal("labor_reallocation_outlook not listed")
}

func toolErrorText(res *sdk.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*sdk.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

func TestLaborReallocationOutlook_EchoIsByteExactForMixedCaseAndMultibyteIds(t *testing.T) {
	for _, id := range []string{"Sched-AbC_123.Z/x", "Ünï-Çödé-é", "日本-シフト-😀"} {
		out, res := callOutlook(t, map[string]any{"scheduledShiftId": id})
		if res.IsError || out["scheduledShiftId"] != id {
			t.Fatalf("echo = %v (error=%v), want %q", out["scheduledShiftId"], res.IsError, id)
		}
	}
}

// Over MCP the property is a plain optional string (like fromPathId): omit it or
// send an empty string. A JSON null is refused by the input schema, unlike the
// REST route where null counts as omitted (ADR 0041).
func TestLaborReallocationOutlook_NullIsAToolErrorAndEmptyOrOmittedIsAbsent(t *testing.T) {
	args := map[string]any{"siteCode": "WH1", "shiftId": "S1", "scheduledShiftId": nil, "toPathId": "pack",
		"candidates": []any{map[string]any{"associateId": "a1", "fromPathId": "pick"}}}
	res, err := connect(t, newOutlookServer(t, outlookGaps)).CallTool(context.Background(), &sdk.CallToolParams{Name: "labor_reallocation_outlook", Arguments: args})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatalf("a null scheduledShiftId must be refused over MCP, got %+v", res)
	}
	if err == nil && !strings.Contains(toolErrorText(res), "scheduledShiftId") {
		t.Fatalf("tool error %q does not name scheduledShiftId", toolErrorText(res))
	}
	for name, extra := range map[string]map[string]any{"omitted": nil, "empty": {"scheduledShiftId": ""}} {
		out, res := callOutlook(t, extra)
		if res.IsError {
			t.Fatalf("%s: %+v", name, res)
		}
		if _, present := out["scheduledShiftId"]; present {
			t.Fatalf("%s: an absent scheduledShiftId must be omitted, got %v", name, out["scheduledShiftId"])
		}
	}
}

// The name is camelCase only (ADR 0041): the snake_case spelling is another
// contract's and the tool's closed input schema refuses it.
func TestLaborReallocationOutlook_RefusesTheSnakeCaseSpelling(t *testing.T) {
	args := map[string]any{"siteCode": "WH1", "shiftId": "S1", "scheduled_shift_id": outlookScheduledShift, "toPathId": "pack",
		"candidates": []any{map[string]any{"associateId": "a1", "fromPathId": "pick"}}}
	res, err := connect(t, newOutlookServer(t, outlookGaps)).CallTool(context.Background(), &sdk.CallToolParams{Name: "labor_reallocation_outlook", Arguments: args})
	if err == nil && (res == nil || !res.IsError) {
		t.Fatalf("scheduled_shift_id must be refused, got %+v", res)
	}
}
