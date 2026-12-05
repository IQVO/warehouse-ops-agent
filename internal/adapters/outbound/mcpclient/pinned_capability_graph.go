package mcpclient

import (
	_ "embed"
	"encoding/json"
	"fmt"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/capabilitygraph"
)

// capabilityGraphVersion is the graph format the pinned copy is written in
// (the `version` field of warehouse-docs' agent-capability-graph.json).
const capabilityGraphVersion = 1

// pinnedCapabilityGraph is warehouse-docs' docs/architecture/agent-capability-
// graph.json on main, byte-identical: the Agentic coordination model's routing
// table (one route per MCP tool and A2A skill with its authority level and
// confirmation). Pinned like any producer contract; cmd/agent holds the
// reasoner's allow-list to it at startup (ADR 0036). Refresh it with
// scripts/pin_capability_graph.sh once the catalogue regenerates; the drift
// job (PIN_DRIFT=1) fails while the pin is behind.
//
//go:embed testdata/agent-capability-graph.json
var pinnedCapabilityGraph []byte

// capabilityGraphDTO is the wire shape of the graph; the domain owns none of it.
type capabilityGraphDTO struct {
	Version         int                   `json:"version"`
	Supervisor      string                `json:"supervisor"`
	MaxHops         int                   `json:"maxHops"`
	UnmatchedIntent string                `json:"unmatchedIntent"`
	Routes          []capabilityRouteDTO  `json:"routes"`
	Ambiguous       []capabilityIntentDTO `json:"ambiguous"`
}

type capabilityRouteDTO struct {
	Context      string `json:"context"`
	Surface      string `json:"surface"`
	Name         string `json:"name"`
	Action       string `json:"action"`
	Resource     string `json:"resource"`
	Authority    string `json:"authority"`
	ChangesState bool   `json:"changesState"`
	Confirmation string `json:"confirmation"`
}

type capabilityIntentDTO struct {
	Action   string   `json:"action"`
	Resource string   `json:"resource"`
	Contexts []string `json:"contexts"`
}

// DecodeCapabilityGraph decodes a graph in the pinned JSON shape and hands it
// to the domain for validation.
func DecodeCapabilityGraph(data []byte) (*capabilitygraph.Graph, error) {
	var dto capabilityGraphDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return nil, fmt.Errorf("capability graph: %w", err)
	}
	if dto.Version != capabilityGraphVersion {
		return nil, fmt.Errorf("capability graph: version %d, want %d", dto.Version, capabilityGraphVersion)
	}
	routes := make([]capabilitygraph.Route, 0, len(dto.Routes))
	for _, r := range dto.Routes {
		routes = append(routes, capabilitygraph.Route{
			Context: r.Context, Surface: r.Surface, Name: r.Name, Action: r.Action, Resource: r.Resource,
			Authority: r.Authority, ChangesState: r.ChangesState, Confirmation: r.Confirmation,
		})
	}
	intents := make([]capabilitygraph.Intent, 0, len(dto.Ambiguous))
	for _, a := range dto.Ambiguous {
		intents = append(intents, capabilitygraph.Intent{Action: a.Action, Resource: a.Resource, Contexts: a.Contexts})
	}
	return capabilitygraph.New(dto.Supervisor, dto.MaxHops, dto.UnmatchedIntent, routes, intents)
}

// PinnedCapabilityGraph decodes the pinned copy; an error means the pin is
// not a graph this binary can route on, and the caller aborts boot.
func PinnedCapabilityGraph() (*capabilitygraph.Graph, error) {
	return DecodeCapabilityGraph(pinnedCapabilityGraph)
}
