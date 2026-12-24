package capabilitygraph

import (
	"reflect"
	"sort"
	"testing"

	"pgregory.net/rapid"
)

// Reference oracles for the capability graph, as linear scans over the route list (never
// the graph's own index). Context and tool names come from slash-free pools: allow-list
// entries are "<upstream>/<tool>" and fleet context names carry no slash.

func cgRoute() *rapid.Generator[Route] {
	return rapid.Custom(func(t *rapid.T) Route {
		r := Route{
			Context:      rapid.SampledFrom([]string{"wes", "wfm", "dock"}).Draw(t, "context"),
			Surface:      rapid.SampledFrom([]string{SurfaceMCP, SurfaceMCP, SurfaceA2A}).Draw(t, "surface"),
			Name:         rapid.SampledFrom([]string{"get_a", "get_b", "release"}).Draw(t, "name"),
			Action:       rapid.SampledFrom([]string{"read", "act"}).Draw(t, "action"),
			Authority:    rapid.SampledFrom([]string{"L1", "L2", "L3", "L4", ""}).Draw(t, "authority"),
			Confirmation: rapid.SampledFrom([]string{ConfirmationNone, ConfirmationHuman, ConfirmationEnvelope, ConfirmationUnclassified, "bogus"}).Draw(t, "confirmation"),
		}
		// One route in eight lacks a context, a name or an action (New must refuse the graph).
		if rapid.IntRange(0, 7).Draw(t, "incomplete") == 0 {
			switch rapid.IntRange(0, 2).Draw(t, "blank") {
			case 0:
				r.Context = ""
			case 1:
				r.Name = ""
			default:
				r.Action = ""
			}
		}
		return r
	})
}

// cgValid is the reference reading of New's acceptance rule.
func cgValid(supervisor, unmatched string, routes []Route) bool {
	if supervisor == "" || unmatched != "reject" || len(routes) == 0 {
		return false
	}
	for i, r := range routes {
		if r.Context == "" || r.Name == "" || r.Action == "" {
			return false
		}
		for _, o := range routes[:i] {
			if r.Surface == SurfaceMCP && o.Surface == SurfaceMCP && o.Context == r.Context && o.Name == r.Name {
				return false
			}
		}
	}
	return true
}

// cgFind is the MCP route a (context, tool) pair names, by linear scan.
func cgFind(routes []Route, context, tool string) (Route, bool) {
	for _, r := range routes {
		if r.Surface == SurfaceMCP && r.Context == context && r.Name == tool {
			return r, true
		}
	}
	return Route{}, false
}

func cgContains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// TestGraphMatchesItsLinearScanOracleProp: New accepts exactly the graphs the reference rule
// accepts (supervisor, reject, at least one route, every route complete, no MCP route twice);
// an accepted graph resolves exactly the MCP routes a linear scan finds, admits on the
// reasoner allow-list exactly the routes that need no confirmation (or are unclassified AND
// listed as pending), reports the refusals sorted by upstream then tool, and names as stale
// exactly the pending entries the graph no longer shows as unclassified, in list order.
func TestGraphMatchesItsLinearScanOracleProp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		supervisor := rapid.SampledFrom([]string{"warehouse-ops-agent", "warehouse-ops-agent", ""}).Draw(t, "supervisor")
		unmatched := rapid.SampledFrom([]string{"reject", "reject", "reject", "route", ""}).Draw(t, "unmatched")
		routes := rapid.SliceOfN(cgRoute(), 0, 6).Draw(t, "routes")
		g, err := New(supervisor, 2, unmatched, routes, nil)
		if want := cgValid(supervisor, unmatched, routes); want != (err == nil) || (err == nil) != (g != nil) {
			t.Fatalf("New(%q, %q, %+v) = %v, %v; reference says valid=%v", supervisor, unmatched, routes, g, err, want)
		}
		if g == nil {
			return
		}
		contexts, tools := []string{"wes", "wfm", "dock", "nope"}, []string{"get_a", "get_b", "release", "nope"}
		cgCheckResolve(t, g, routes, contexts, tools)
		allowed := rapid.MapOfN(rapid.SampledFrom(contexts), rapid.SliceOfNDistinct(rapid.SampledFrom(tools), 0, 3, func(s string) string { return s }), 0, 4).Draw(t, "allowed")
		var keys []string
		for _, r := range routes {
			keys = append(keys, r.Context+"/"+r.Name)
		}
		entry := rapid.SampledFrom([]string{"wes/get_a", "wfm/get_b", "dock/release", "nope/nope"})
		if len(keys) > 0 {
			entry = rapid.OneOf(entry, rapid.SampledFrom(keys)) // half the time an entry the graph has
		}
		pending := rapid.SliceOfN(entry, 0, 3).Draw(t, "pending")
		cgCheckAllowList(t, g, routes, allowed, pending)
		var stale []string
		for _, p := range pending {
			if r, ok := cgFindKey(routes, p); !ok || r.Confirmation != ConfirmationUnclassified {
				stale = append(stale, p)
			}
		}
		if got := g.StalePending(pending); !reflect.DeepEqual(got, stale) {
			t.Fatalf("StalePending(%v) = %v, reference %v", pending, got, stale)
		}
	})
}

// cgCheckResolve compares Resolve with the linear scan over every (context, tool) pair.
func cgCheckResolve(t *rapid.T, g *Graph, routes []Route, contexts, tools []string) {
	for _, c := range contexts {
		for _, tool := range tools {
			got, ok := g.Resolve(c, tool)
			want, wantOK := cgFind(routes, c, tool)
			if ok != wantOK || got != want {
				t.Fatalf("Resolve(%s, %s) = %+v %v, scan %+v %v", c, tool, got, ok, want, wantOK)
			}
		}
	}
}

// cgCheckAllowList compares the reasoner allow-list check with the reference rule.
func cgCheckAllowList(t *rapid.T, g *Graph, routes []Route, allowed map[string][]string, pending []string) {
	var want []string
	for u, ts := range allowed {
		for _, tool := range ts {
			r, ok := cgFind(routes, u, tool)
			admitted := ok && (r.Confirmation == ConfirmationNone || r.Confirmation == ConfirmationUnclassified && cgContains(pending, u+"/"+tool))
			if !admitted {
				want = append(want, u+"/"+tool)
			}
		}
	}
	sort.Strings(want) // slash-free names: string order is (upstream, tool) order
	var got []string
	for _, v := range g.CheckReasonerAllowList(allowed, pending) {
		if v.Reason == "" {
			t.Fatalf("violation %q carries no reason", v.Entry)
		}
		got = append(got, v.Entry)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("allow-list %v (pending %v) refused %v, reference %v", allowed, pending, got, want)
	}
}

// cgFindKey resolves an allow-list entry "<upstream>/<tool>" by linear scan.
func cgFindKey(routes []Route, entry string) (Route, bool) {
	for _, r := range routes {
		if r.Surface == SurfaceMCP && r.Context+"/"+r.Name == entry {
			return r, true
		}
	}
	return Route{}, false
}
