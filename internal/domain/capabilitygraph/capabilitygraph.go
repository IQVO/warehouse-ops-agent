// Package capabilitygraph holds the fleet's capability graph: the routing
// table of the Agentic coordination model (warehouse-docs,
// docs/architecture/agentic-coordination.md). One route per MCP tool and A2A
// skill, generated from the agent catalogue with its owning context, intent,
// authority level (AS-1) and the confirmation a caller must apply.
//
// Pure: no IO and no wire shape. The mcpclient adapter decodes the pinned
// JSON into these types; this package validates and answers from them.
package capabilitygraph

import (
	"fmt"
	"sort"
	"strings"
)

// Confirmation a route requires of its caller, by authority level.
const (
	ConfirmationNone         = "none"         // L1 inform, L2 recommend
	ConfirmationHuman        = "human"        // L3 act on approval
	ConfirmationEnvelope     = "envelope"     // L4 act within an envelope
	ConfirmationUnclassified = "unclassified" // no level declared yet (AS-1 wave pending)
)

// SurfaceMCP is the surface the supervisor calls; A2A skills carry SurfaceA2A.
const (
	SurfaceMCP = "mcp"
	SurfaceA2A = "a2a"
)

// Route is one MCP tool or A2A skill.
type Route struct {
	Context      string
	Surface      string
	Name         string
	Action       string
	Resource     string
	Authority    string
	ChangesState bool
	Confirmation string
}

// Intent is owned by more than one context: resolvable only when the goal
// names the owning context.
type Intent struct {
	Action   string
	Resource string
	Contexts []string
}

// Graph is a validated capability graph with its MCP routes indexed by
// allow-list key (<upstream>/<tool>).
type Graph struct {
	Supervisor      string
	MaxHops         int
	UnmatchedIntent string
	Routes          []Route
	Ambiguous       []Intent

	byMCP map[string]Route
}

// RouteKey is the allow-list form of a route: <upstream>/<tool>.
func RouteKey(context, tool string) string { return context + "/" + tool }

// New validates a decoded graph. One without a supervisor, whose unmatched
// intent is anything but reject, without routes, with a route lacking its
// context, name or action, or with the same MCP route twice is rejected: the
// supervisor must never route on a table it could not read completely.
func New(supervisor string, maxHops int, unmatchedIntent string, routes []Route, ambiguous []Intent) (*Graph, error) {
	if supervisor == "" {
		return nil, fmt.Errorf("capability graph: no supervisor")
	}
	if unmatchedIntent != "reject" {
		return nil, fmt.Errorf("capability graph: unmatchedIntent %q, want %q", unmatchedIntent, "reject")
	}
	if len(routes) == 0 {
		return nil, fmt.Errorf("capability graph: no routes")
	}
	g := &Graph{Supervisor: supervisor, MaxHops: maxHops, UnmatchedIntent: unmatchedIntent, Routes: routes, Ambiguous: ambiguous}
	g.byMCP = make(map[string]Route, len(routes))
	for _, r := range routes {
		if r.Context == "" || r.Name == "" || r.Action == "" {
			return nil, fmt.Errorf("capability graph: route %q lacks context, name or action", RouteKey(r.Context, r.Name))
		}
		if r.Surface != SurfaceMCP {
			continue
		}
		key := RouteKey(r.Context, r.Name)
		if _, dup := g.byMCP[key]; dup {
			return nil, fmt.Errorf("capability graph: duplicate MCP route %s", key)
		}
		g.byMCP[key] = r
	}
	return g, nil
}

// Resolve returns the MCP route an allow-list entry names.
func (g *Graph) Resolve(context, tool string) (Route, bool) {
	r, ok := g.byMCP[RouteKey(context, tool)]
	return r, ok
}

// Violation is one allow-list entry the graph refuses, with the reason.
type Violation struct {
	Entry  string
	Reason string
}

// CheckReasonerAllowList holds every LLM_TOOL_ALLOWLIST entry to the graph:
// the model may only call a route that needs no confirmation (L1 or L2). A
// route still lacking its level (AS-1 wave pending) is admitted only when the
// entry is on pending, so the exception list is explicit and can only shrink
// (StalePending names the entries that must leave it). The result is sorted by
// entry, so a refusal is deterministic.
func (g *Graph) CheckReasonerAllowList(allowed map[string][]string, pending []string) []Violation {
	var out []Violation
	upstreams := make([]string, 0, len(allowed))
	for u := range allowed {
		upstreams = append(upstreams, u)
	}
	sort.Strings(upstreams)
	for _, u := range upstreams {
		tools := append([]string(nil), allowed[u]...)
		sort.Strings(tools)
		for _, t := range tools {
			if v, refused := g.refuse(RouteKey(u, t), pending); refused {
				out = append(out, v)
			}
		}
	}
	return out
}

func (g *Graph) refuse(entry string, pending []string) (Violation, bool) {
	r, ok := g.byMCP[entry]
	if !ok {
		return Violation{Entry: entry, Reason: "no route in the capability graph"}, true
	}
	if r.Confirmation == ConfirmationNone {
		return Violation{}, false
	}
	if r.Confirmation == ConfirmationUnclassified {
		for _, p := range pending {
			if p == entry {
				return Violation{}, false
			}
		}
		return Violation{Entry: entry, Reason: "the route declares no authority level yet (AS-1 wave pending) and the entry is not a listed exception"}, true
	}
	return Violation{Entry: entry, Reason: fmt.Sprintf("the route requires %s confirmation (%s)", r.Confirmation, r.Authority)}, true
}

// StalePending returns the pending entries that must leave the list, in list
// order: one that this graph no longer shows as unclassified (the wave tagged
// it, or the route is gone) no longer needs the exception.
func (g *Graph) StalePending(pending []string) []string {
	var stale []string
	for _, p := range pending {
		r, ok := g.byMCP[p]
		if !ok {
			stale = append(stale, p)
			continue
		}
		if r.Confirmation != ConfirmationUnclassified {
			stale = append(stale, p)
		}
	}
	return stale
}

// Format renders violations for a startup error, one per line.
func Format(violations []Violation) string {
	lines := make([]string, 0, len(violations))
	for _, v := range violations {
		lines = append(lines, v.Entry+": "+v.Reason)
	}
	return strings.Join(lines, "; ")
}
