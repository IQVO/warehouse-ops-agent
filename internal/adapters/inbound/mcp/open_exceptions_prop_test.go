package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/claudioed/warehouse-ops-agent/internal/application/usecases"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// propSignals is one path's three upstream readings.
type propSignals struct {
	over, under bool
	stuck       int
}

func (s propSignals) count() int {
	n := s.stuck
	if n > 1 {
		n = 1
	}
	if s.over {
		n++
	}
	if s.under {
		n++
	}
	return n
}

type propWes struct{ by map[string]propSignals }

func (f propWes) GetBacklogTelemetry(_ context.Context, pathId string) (ports.BacklogTelemetry, error) {
	return ports.BacklogTelemetry{PathId: pathId, BacklogDepth: 10, WIP: 2, OverAlarmThreshold: f.by[pathId].over}, nil
}

func (f propWes) GetRebalanceRecommendation(context.Context, string) (ports.RebalanceRecommendation, error) {
	return ports.RebalanceRecommendation{}, nil
}

type propWfm struct{ by map[string]propSignals }

func (f propWfm) GetStaffingGap(_ context.Context, _, _, pathId string) (ports.StaffingGap, error) {
	return ports.StaffingGap{PathId: pathId, PlannedHeads: 5, ActiveHeads: 3, Understaffed: f.by[pathId].under}, nil
}

type propFe struct{ by map[string]propSignals }

func (f propFe) GetQueueStatus(_ context.Context, processPath string) (ports.QueueStatus, error) {
	return ports.QueueStatus{ProcessPath: processPath, Depth: 1}, nil
}

func (f propFe) DiagnoseStuckTasks(context.Context, int) (ports.StuckTasksResult, error) {
	var res ports.StuckTasksResult
	for path, s := range f.by {
		for i := 0; i < s.stuck; i++ {
			res.Tasks = append(res.Tasks, ports.StuckTask{TaskId: fmt.Sprintf("%s-%d", path, i), Type: path})
		}
	}
	res.Count = len(res.Tasks)
	return res, nil
}

func propDeps(by map[string]propSignals) Deps {
	var targets []usecases.PathTarget
	for _, p := range []string{"p0", "p1", "p2", "p3", "p4"} {
		if _, ok := by[p]; ok {
			targets = append(targets, usecases.PathTarget{SiteCode: "WH1", PathId: p, ProcessPath: p})
		}
	}
	return Deps{DailyBrief: &usecases.DailyBrief{
		Facility: &fakeFacility{sites: ports.SitesResult{Sites: []ports.SiteRef{{Code: "WH1", Name: "One"}}}},
		Wes:      propWes{by}, Fe: propFe{by}, Wfm: propWfm{by}, Targets: targets,
		Now: func() time.Time { return time.Unix(0, 0) },
	}}
}

var propSeverityRank = map[string]int{"critical": 0, "warning": 1, "info": 2}

func propSignalsByPath(t *rapid.T) map[string]propSignals {
	by := map[string]propSignals{}
	for _, p := range []string{"p0", "p1", "p2", "p3", "p4"} {
		if rapid.Bool().Draw(t, "has-"+p) {
			by[p] = propSignals{over: rapid.Bool().Draw(t, "over-"+p), under: rapid.Bool().Draw(t, "under-"+p), stuck: rapid.IntRange(0, 2).Draw(t, "stuck-"+p)}
		}
	}
	return by
}

// propWantSeverity is the correlation rule: two independent signals warn, three are critical, one is noise.
func propWantSeverity(by map[string]propSignals) map[string]string {
	want := map[string]string{}
	for p, s := range by {
		switch n := s.count(); {
		case n >= 3:
			want[p] = "critical"
		case n == 2:
			want[p] = "warning"
		}
	}
	return want
}

func propCheckBrief(t *rapid.T, deps Deps, want map[string]string) {
	brief, err := deps.getDailyBrief(context.Background(), dailyBriefInput{})
	if err != nil || len(brief.OpenExceptions) != len(want) {
		t.Fatalf("brief: %d exceptions, %v; want %d (%v)", len(brief.OpenExceptions), err, len(want), want)
	}
	for i, e := range brief.OpenExceptions {
		if want[e.PathId] != e.Severity || (i > 0 && propSeverityRank[brief.OpenExceptions[i-1].Severity] > propSeverityRank[e.Severity]) {
			t.Fatalf("exception %d = %+v, want %v ranked critical-first", i, e, want)
		}
	}
}

func propCheckFilter(t *rapid.T, deps Deps, want map[string]string, filter string) {
	got, err := deps.listOpenExceptions(context.Background(), listOpenExceptionsInput{Severity: filter})
	if err != nil {
		t.Fatalf("severity %q: %v", filter, err)
	}
	lowest := 2
	if filter != "" {
		lowest = propSeverityRank[filter]
	}
	var wantPaths, gotPaths []string
	for p, sev := range want {
		if propSeverityRank[sev] <= lowest {
			wantPaths = append(wantPaths, p)
		}
	}
	for _, e := range got.Exceptions {
		gotPaths = append(gotPaths, e.PathId)
	}
	slices.Sort(wantPaths)
	slices.Sort(gotPaths)
	if got.Count != len(got.Exceptions) || !slices.Equal(wantPaths, gotPaths) {
		t.Fatalf("filter %q: got %v (count %d), want %v", filter, gotPaths, got.Count, wantPaths)
	}
}

// TestOpenExceptionsAreCorrelatedRankedAndFilteredProp: for any readings of up to five paths, a path is an open
// exception exactly when at least two independent signals fire (critical at three, else warning); the list is
// ranked critical-first; list_open_exceptions with a minimum severity returns exactly the exceptions at or above
// it (none filtered for an empty filter); an out-of-vocabulary severity is an error that names it, never a
// silent "everything" or "nothing".
func TestOpenExceptionsAreCorrelatedRankedAndFilteredProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		by := propSignalsByPath(t)
		deps := propDeps(by)
		want := propWantSeverity(by)
		propCheckBrief(t, deps, want)
		propCheckFilter(t, deps, want, rapid.SampledFrom([]string{"", "info", "warning", "critical"}).Draw(t, "filter"))
		bad := rapid.StringN(1, 8, -1).Filter(func(s string) bool { _, ok := propSeverityRank[s]; return !ok }).Draw(t, "bad")
		if _, err := deps.listOpenExceptions(context.Background(), listOpenExceptionsInput{Severity: bad}); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("%q", bad)) {
			t.Fatalf("severity %q: err = %v, want a refusal naming it", bad, err)
		}
	})
}

// propSession connects an in-memory MCP client to the real server so tool arguments go through the SDK's
// schema validation and decoding exactly as on the wire.
func propSession(tb testing.TB, deps Deps) *sdk.ClientSession {
	tb.Helper()
	ctx := context.Background()
	clientT, serverT := sdk.NewInMemoryTransports()
	srv := NewServer(deps)
	ss, err := srv.Connect(ctx, serverT, nil)
	if err != nil {
		tb.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "pbt", Version: "0"}, nil).Connect(ctx, clientT, nil)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = cs.Close(); _ = ss.Close() })
	return cs
}

// FuzzListOpenExceptionsArguments: arbitrary JSON offered as the arguments of list_open_exceptions never
// panics the server, and the call only succeeds when the arguments are an object whose severity is absent,
// null, empty or one of info, warning, critical (untrusted input is rejected, never defaulted).
func FuzzListOpenExceptionsArguments(f *testing.F) {
	cs := propSession(f, newTestDeps(true))
	for _, s := range []string{
		`{}`, `null`, `[]`, `"x"`, `{"severity":"critical"}`, `{"severity":"CRITICAL"}`, `{"severity":""}`, `{"severity":null}`,
		`{"severity":1}`, `{"severity":"warning","extra":1}`, `{"Severity":"info"}`, `{"severity":["info"]}`,
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if !json.Valid(raw) {
			return
		}
		res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "list_open_exceptions", Arguments: json.RawMessage(raw)})
		if err != nil || res.IsError {
			return
		}
		assertAcceptedSeverityArgs(t, raw)
	})
}

// assertAcceptedSeverityArgs: arguments the server accepted are an object (or null) whose severity, in any
// case of the key, is absent, null, empty or in the vocabulary.
func assertAcceptedSeverityArgs(t *testing.T, raw []byte) {
	t.Helper()
	var args map[string]json.RawMessage
	if json.Unmarshal(raw, &args) != nil && string(raw) != "null" {
		t.Fatalf("call succeeded with non-object arguments %q", raw)
	}
	for k, v := range args {
		if !strings.EqualFold(k, "severity") {
			continue
		}
		var sev *string
		if json.Unmarshal(v, &sev) != nil {
			t.Fatalf("call succeeded with a non-string severity in %q", raw)
		}
		if sev != nil && *sev != "" && *sev != "info" && *sev != "warning" && *sev != "critical" {
			t.Fatalf("call succeeded with severity %q", *sev)
		}
	}
}
