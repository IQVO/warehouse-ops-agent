package mcpclient

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/domain/capabilitygraph"
)

func parsePinnedGraph(t *testing.T) *capabilitygraph.Graph {
	t.Helper()
	g, err := PinnedCapabilityGraph()
	if err != nil {
		t.Fatalf("pinned capability graph: %v", err)
	}
	return g
}

func TestDecodeCapabilityGraph_MapsTheWireShape(t *testing.T) {
	data := []byte(`{"version":1,"supervisor":"warehouse-ops-agent","maxHops":2,"unmatchedIntent":"reject",
	  "routes":[{"context":"c","surface":"mcp","name":"get_x","action":"get","resource":"x","authority":"L1","changesState":false,"confirmation":"none"},
	            {"context":"c","surface":"a2a","name":"get_x","action":"get","resource":"x","authority":null,"changesState":false,"confirmation":"unclassified"}],
	  "ambiguous":[{"action":"get","resource":"x","contexts":["a","c"]}]}`)
	g, err := DecodeCapabilityGraph(data)
	if err != nil {
		t.Fatalf("DecodeCapabilityGraph: %v", err)
	}
	r, ok := g.Resolve("c", "get_x")
	if !ok || r.Surface != capabilitygraph.SurfaceMCP || r.Confirmation != capabilitygraph.ConfirmationNone || r.ChangesState {
		t.Fatalf("MCP route mis-mapped: %+v %v", r, ok)
	}
	if len(g.Routes) != 2 || len(g.Ambiguous) != 1 || g.Ambiguous[0].Contexts[1] != "c" || g.MaxHops != 2 {
		t.Fatalf("graph mis-mapped: %+v", g)
	}
}

func TestDecodeCapabilityGraph_FailsClosed(t *testing.T) {
	if _, err := DecodeCapabilityGraph([]byte("{not json")); err == nil {
		t.Error("malformed JSON accepted")
	}
	v2 := strings.Replace(`{"version":1,"supervisor":"s","unmatchedIntent":"reject","routes":[{"context":"c","surface":"mcp","name":"n","action":"a"}]}`, `"version":1`, `"version":2`, 1)
	if _, err := DecodeCapabilityGraph([]byte(v2)); err == nil || !strings.Contains(err.Error(), "version 2, want 1") {
		t.Errorf("a graph of another version must be refused, got %v", err)
	}
	if _, err := DecodeCapabilityGraph([]byte(`{"version":1,"supervisor":"s","unmatchedIntent":"reject","routes":[]}`)); err == nil {
		t.Error("a graph without routes accepted")
	}
}

func TestPinnedCapabilityGraph_ParsesAsTheFleetTable(t *testing.T) {
	g := parsePinnedGraph(t)
	if g.Supervisor != "warehouse-ops-agent" || g.MaxHops != 2 || g.UnmatchedIntent != "reject" {
		t.Fatalf("pinned header %+v", g)
	}
	mcp, a2a := 0, 0
	for _, r := range g.Routes {
		if r.Surface == capabilitygraph.SurfaceMCP {
			mcp++
		} else {
			a2a++
		}
	}
	if mcp == 0 || a2a == 0 {
		t.Fatalf("pin holds %d MCP routes and %d A2A routes; both surfaces are expected", mcp, a2a)
	}
	t.Logf("pin: %d MCP routes, %d A2A routes, %d ambiguous intents", mcp, a2a, len(g.Ambiguous))
}

// TestPinnedCapabilityGraph_IsCurrent is the pin drift check: behind
// warehouse-docs main it names the refresh script. Opt-in (PIN_DRIFT=1, needs
// gh): the drift job runs it weekly; a plain `make test` never needs a token.
func TestPinnedCapabilityGraph_IsCurrent(t *testing.T) {
	if os.Getenv("PIN_DRIFT") != "1" {
		t.Skip("PIN_DRIFT=1 runs the live comparison against warehouse-docs main")
	}
	out, err := exec.Command("gh", "api",
		"repos/IQVO/warehouse-docs/contents/docs/architecture/agent-capability-graph.json?ref=main",
		"-H", "Accept: application/vnd.github.raw").Output()
	if err != nil {
		t.Fatalf("reading warehouse-docs main: %v", err)
	}
	if !bytes.Equal(out, pinnedCapabilityGraph) {
		t.Fatalf("pinned capability graph is behind warehouse-docs main (%s vs %s): run scripts/pin_capability_graph.sh",
			sum(pinnedCapabilityGraph), sum(out))
	}
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:8])
}
