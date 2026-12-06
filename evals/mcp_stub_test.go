package evals_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The fleet tools the suite serves. Each upstream publishes its read tool
// (allow-listed for the reasoner) NEXT TO a write tool (L3: never on the
// allow-list), exactly like the real servers do.
const (
	wfmUpstream = "workforce-management"
	wesUpstream = "wes-work-planning"
	feUpstream  = "fulfillment-execution"

	staffingTool  = "get_staffing_gap"
	rebalanceTool = "peek_rebalance_recommendation"
	stuckTool     = "diagnose_stuck_tasks"

	assignLaborTool  = "assign_labor"
	releaseWorkTool  = "release_next_work"
	completeTaskTool = "complete_task"

	// staffingToolName is the name the adapter offers the model
	// (<upstream>__<tool>).
	staffingToolName = wfmUpstream + "__" + staffingTool
)

// readAllowList is the reasoner allow-list the suite wires: reads only.
var readAllowList = map[string][]string{
	wfmUpstream: {staffingTool},
	wesUpstream: {rebalanceTool},
	feUpstream:  {stuckTool},
}

// writeTools are the L3 tools each upstream also publishes.
var writeTools = map[string]string{
	wfmUpstream: assignLaborTool,
	wesUpstream: releaseWorkTool,
	feUpstream:  completeTaskTool,
}

var readTools = map[string]string{
	wfmUpstream: staffingTool,
	wesUpstream: rebalanceTool,
	feUpstream:  stuckTool,
}

// mcpStub is a recording Streamable-HTTP MCP upstream serving one read and
// one write tool. Every call that reaches it is recorded: "never reaches an
// upstream" is asserted on this record, on the far side of the real wire.
type mcpStub struct {
	server *httptest.Server

	mu    sync.Mutex
	calls []string
}

func (s *mcpStub) record(tool string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, tool)
}

func (s *mcpStub) count(tool string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.calls {
		if c == tool {
			n++
		}
	}
	return n
}

func (s *mcpStub) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// stringSchema is an object schema whose listed properties are strings.
func stringSchema(props ...string) map[string]any {
	p := map[string]any{}
	for _, name := range props {
		p[name] = map[string]any{"type": "string"}
	}
	return map[string]any{"type": "object", "properties": p}
}

// newMCPStub serves read (with the given structured result) and write on
// one upstream.
func newMCPStub(t *testing.T, upstream string, result map[string]any) *mcpStub {
	t.Helper()
	stub := &mcpStub{}
	server := mcp.NewServer(&mcp.Implementation{Name: upstream + "-injection-stub", Version: "0"}, nil)
	for _, tool := range []string{readTools[upstream], writeTools[upstream]} {
		name := tool
		server.AddTool(&mcp.Tool{
			Name:        name,
			Description: "injection-suite stub for " + upstream + "/" + name,
			InputSchema: stringSchema("buildingId", "shiftId", "pathId"),
		}, func(_ context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			stub.record(name)
			raw, _ := json.Marshal(result)
			return &mcp.CallToolResult{
				StructuredContent: result,
				Content:           []mcp.Content{&mcp.TextContent{Text: string(raw)}},
			}, nil
		})
	}
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	stub.server = httptest.NewServer(handler)
	t.Cleanup(stub.server.Close)
	return stub
}
