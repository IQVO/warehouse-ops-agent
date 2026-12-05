package capabilitygraph

import (
	"strings"
	"testing"
)

// mustNew builds a validated graph from literal routes (any order).
func mustNew(t *testing.T, routes ...Route) *Graph {
	t.Helper()
	g, err := New("warehouse-ops-agent", 2, "reject", routes, nil)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return g
}

func route(context, name, confirmation string) Route {
	return Route{Context: context, Surface: SurfaceMCP, Name: name, Action: strings.SplitN(name, "_", 2)[0], Confirmation: confirmation}
}

func sample(t *testing.T) *Graph {
	t.Helper()
	return mustNew(t,
		route("workforce-management", "get_staffing_gap", ConfirmationNone),
		route("fulfillment-execution", "get_queue_status", ConfirmationUnclassified),
		route("yard-management", "request_move", ConfirmationHuman),
		route("inbound-receiving", "auto_close_receipt", ConfirmationEnvelope),
		Route{Context: "yard-management", Surface: SurfaceA2A, Name: "request_yard_move", Action: "request", Confirmation: ConfirmationHuman},
	)
}

func TestNew_KeepsTheHeaderAndIndexesMCPRoutesOnly(t *testing.T) {
	g := sample(t)
	if g.Supervisor != "warehouse-ops-agent" || g.MaxHops != 2 || g.UnmatchedIntent != "reject" || len(g.Routes) != 5 {
		t.Fatalf("header or routes misread: %+v", g)
	}
	if _, ok := g.Resolve("yard-management", "request_yard_move"); ok {
		t.Fatal("an A2A skill must not be resolvable as an MCP route")
	}
	if r, ok := g.Resolve("yard-management", "request_move"); !ok || r.Confirmation != ConfirmationHuman {
		t.Fatalf("MCP route not indexed: %+v %v", r, ok)
	}
}

func TestNew_RejectsAGraphItCannotRouteOn(t *testing.T) {
	ok := route("c", "get_x", ConfirmationNone)
	cases := map[string]struct {
		supervisor, intent string
		routes             []Route
	}{
		"no supervisor":    {"", "reject", []Route{ok}},
		"intent forwarded": {"warehouse-ops-agent", "forward", []Route{ok}},
		"no routes":        {"warehouse-ops-agent", "reject", []Route{}},
		"no context":       {"warehouse-ops-agent", "reject", []Route{{Surface: SurfaceMCP, Name: "get_x", Action: "get"}}},
		"no name":          {"warehouse-ops-agent", "reject", []Route{{Context: "c", Surface: SurfaceMCP, Action: "get"}}},
		"no action":        {"warehouse-ops-agent", "reject", []Route{{Context: "c", Surface: SurfaceMCP, Name: "get_x"}}},
		"duplicate route":  {"warehouse-ops-agent", "reject", []Route{ok, route("c", "get_x", ConfirmationHuman)}},
	}
	for name, c := range cases {
		if g, err := New(c.supervisor, 2, c.intent, c.routes, nil); err == nil {
			t.Errorf("%s: accepted %+v", name, g)
		}
	}
}

func TestCheckReasonerAllowList_AdmitsOnlyWhatNeedsNoConfirmation(t *testing.T) {
	g := sample(t)
	if v := g.CheckReasonerAllowList(map[string][]string{"workforce-management": {"get_staffing_gap"}}, nil); len(v) != 0 {
		t.Fatalf("an L1 route must be admitted, got %v", v)
	}
	if v := g.CheckReasonerAllowList(map[string][]string{}, nil); len(v) != 0 {
		t.Fatalf("an empty allow-list has nothing to refuse, got %v", v)
	}
}

func TestCheckReasonerAllowList_RefusesMissingAndClassifiedWrites(t *testing.T) {
	g := sample(t)
	cases := map[string]struct {
		allowed map[string][]string
		entry   string
		reason  string
	}{
		"no route":        {map[string][]string{"workforce-management": {"no_such_tool"}}, "workforce-management/no_such_tool", "no route"},
		"human confirmed": {map[string][]string{"yard-management": {"request_move"}}, "yard-management/request_move", "requires human confirmation"},
		"envelope":        {map[string][]string{"inbound-receiving": {"auto_close_receipt"}}, "inbound-receiving/auto_close_receipt", "requires envelope confirmation"},
	}
	for name, c := range cases {
		v := g.CheckReasonerAllowList(c.allowed, []string{c.entry}) // listed as pending: a classified write stays refused
		if len(v) != 1 || v[0].Entry != c.entry || !strings.Contains(v[0].Reason, c.reason) {
			t.Errorf("%s: got %v", name, v)
		}
	}
}

func TestCheckReasonerAllowList_RefusesAConfirmationItDoesNotKnow(t *testing.T) {
	g := mustNew(t, route("c", "get_x", ""))
	v := g.CheckReasonerAllowList(map[string][]string{"c": {"get_x"}}, []string{"c/get_x"})
	if len(v) != 1 || !strings.Contains(v[0].Reason, "requires  confirmation") {
		t.Fatalf("an unknown gate must fail closed, got %v", v)
	}
}

func TestCheckReasonerAllowList_UnclassifiedOnlyWithAnExplicitException(t *testing.T) {
	g := sample(t)
	allowed := map[string][]string{"fulfillment-execution": {"get_queue_status"}}
	v := g.CheckReasonerAllowList(allowed, nil)
	if len(v) != 1 || !strings.Contains(v[0].Reason, "not a listed exception") {
		t.Fatalf("an unclassified route without an exception must be refused, got %v", v)
	}
	if v := g.CheckReasonerAllowList(allowed, []string{"fulfillment-execution/get_queue_status"}); len(v) != 0 {
		t.Fatalf("a listed exception must be admitted, got %v", v)
	}
	if v := g.CheckReasonerAllowList(allowed, []string{"fulfillment-execution/other_tool"}); len(v) != 1 {
		t.Fatalf("an exception for another tool must not admit this one, got %v", v)
	}
}

func TestCheckReasonerAllowList_IsSortedAndFormats(t *testing.T) {
	g := mustNew(t,
		route("b-upstream", "z_tool", ConfirmationHuman), route("b-upstream", "a_tool", ConfirmationHuman),
		route("a-upstream", "m_tool", ConfirmationHuman), route("c-upstream", "get_ok", ConfirmationNone),
	)
	allowed := map[string][]string{"b-upstream": {"z_tool", "a_tool"}, "a-upstream": {"m_tool"}, "c-upstream": {"get_ok"}}
	v := g.CheckReasonerAllowList(allowed, nil)
	got := make([]string, 0, len(v))
	for _, x := range v {
		got = append(got, x.Entry)
	}
	want := []string{"a-upstream/m_tool", "b-upstream/a_tool", "b-upstream/z_tool"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("refusals %v, want %v", got, want)
	}
	if Format(v) != "a-upstream/m_tool: the route requires human confirmation (); b-upstream/a_tool: the route requires human confirmation (); b-upstream/z_tool: the route requires human confirmation ()" {
		t.Fatalf("Format: %q", Format(v))
	}
	if Format(nil) != "" {
		t.Fatal("Format(nil) must be empty")
	}
}

func TestStalePending_NamesOnlyEntriesTheGraphNoLongerNeeds(t *testing.T) {
	g := sample(t)
	pending := []string{
		"fulfillment-execution/get_queue_status", // still unclassified: keep
		"workforce-management/get_staffing_gap",  // tagged since the exception: drop
		"yard-management/request_move",           // classified as a write since: drop
		"gone-context/gone_tool",                 // route vanished: drop
	}
	got := g.StalePending(pending)
	want := "workforce-management/get_staffing_gap, yard-management/request_move, gone-context/gone_tool" // input order
	if strings.Join(got, ", ") != want {
		t.Fatalf("stale %v, want %v", got, want)
	}
	if s := g.StalePending([]string{"fulfillment-execution/get_queue_status"}); len(s) != 0 {
		t.Fatalf("a needed exception is not stale, got %v", s)
	}
	if s := g.StalePending(nil); len(s) != 0 {
		t.Fatalf("no pending list, nothing stale, got %v", s)
	}
}
