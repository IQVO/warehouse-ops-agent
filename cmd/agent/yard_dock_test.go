package main

import (
	"testing"

	"github.com/claudioed/warehouse-ops-agent/internal/config"
	"github.com/claudioed/warehouse-ops-agent/internal/ports"
)

// The yard-dock feature matrix (ADR 0035): every part is OFF until its env is
// set, the read side follows the MCP endpoints, and the act follows
// DOCK_SCHEDULING_A2A_URL and needs the dock reads.
func TestNewYardDock_FeatureMatrix(t *testing.T) {
	const a2a = "http://dock-scheduling-a2a:8093/"
	dock := fakeDockClient{}
	yard := fakeYardClient{}
	cases := []struct {
		name        string
		a2aURL      string
		dock        ports.DockSchedulingClient
		yard        ports.YardManagementClient
		signingKey  string
		wantErr     bool
		wantBrief   bool
		wantOutlook bool
		wantAct     bool
	}{
		{"nothing configured: the slice is off", "", nil, nil, "", false, false, false, false},
		{"yard only: a yard-only brief, no proposals", "", nil, yard, "", false, true, false, false},
		{"dock MCP only: brief and token-less outlook, act off (shadow)", "", dock, nil, "", false, true, true, false},
		{"both MCP endpoints: brief and outlook, act off (shadow)", "", dock, yard, "", false, true, true, false},
		{"A2A without the dock reads is a startup error", a2a, nil, nil, "", true, false, false, false},
		{"A2A with a yard-only MCP is a startup error", a2a, nil, yard, "", true, false, false, false},
		{"dock MCP and A2A: the act is on", a2a, dock, nil, "", false, true, true, true},
		{"everything, with a pinned signing key", a2a, dock, yard, "0123456789abcdef0123456789abcdef", false, true, true, true},
		{"a weak signing key is a startup error", a2a, dock, yard, "short", true, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Config{DockSchedulingA2AURL: tc.a2aURL}
			cfg.Act.SigningKey = tc.signingKey
			cfg.Act.TokenTTL = 5 * 60 * 1e9
			got, err := newYardDock(cfg, quietLogger(), tc.dock, tc.yard)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %t", err, tc.wantErr)
			}
			if (got.brief != nil) != tc.wantBrief || (got.outlook != nil) != tc.wantOutlook || (got.act != nil) != tc.wantAct {
				t.Fatalf("brief=%t outlook=%t act=%t, want %t/%t/%t", got.brief != nil, got.outlook != nil, got.act != nil, tc.wantBrief, tc.wantOutlook, tc.wantAct)
			}
		})
	}
}

// With no endpoint set the clients are genuinely nil interfaces (a typed nil
// would pass != nil and panic on first use).
func TestNewOutboundClients_YardIsOffWhenTheEnvIsUnset(t *testing.T) {
	c := newOutboundClients(config.Config{})
	if c.dockScheduling != nil || c.yardManagement != nil {
		t.Fatalf("dock=%v yard=%v, want nil interfaces", c.dockScheduling, c.yardManagement)
	}
	got, err := newYardDock(config.Config{}, quietLogger(), c.dockScheduling, c.yardManagement)
	if err != nil || got.brief != nil || got.outlook != nil || got.act != nil {
		t.Fatalf("an unconfigured agent must have no yard-dock slice: %+v err=%v", got, err)
	}
}

type fakeDockClient struct{ ports.DockSchedulingClient }
type fakeYardClient struct{ ports.YardManagementClient }
