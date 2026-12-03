package config

import (
	"strings"
	"testing"
	"time"
)

// mustLoad calls Load and fails the test on a config error.
func mustLoad(t *testing.T) Config {
	t.Helper()
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	return cfg
}

func TestLoad_ProductMaster_UnsetIsNotConfigured(t *testing.T) {
	t.Setenv("PRODUCT_MASTER_MCP_ENDPOINT", "")
	if got := mustLoad(t).ProductMaster.Endpoint; got != "" {
		t.Errorf("an unset PRODUCT_MASTER_MCP_ENDPOINT must stay empty (= client disabled, fail-open), got %q", got)
	}
}

func TestLoad_ProductMaster_ReadsEndpoint(t *testing.T) {
	const url = "http://product-master-mcp.warehouse-systems.svc.cluster.local:8090/mcp"
	t.Setenv("PRODUCT_MASTER_MCP_ENDPOINT", url)
	if got := mustLoad(t).ProductMaster.Endpoint; got != url {
		t.Errorf("endpoint = %q, want %q", got, url)
	}
}

func TestLoad_InboundReceiving_UnsetIsNotConfigured(t *testing.T) {
	t.Setenv("INBOUND_RECEIVING_MCP_ENDPOINT", "")
	t.Setenv("INBOUND_STALE_RECEIPT_AGE", "")
	cfg := mustLoad(t)
	if cfg.InboundReceiving.Endpoint != "" {
		t.Errorf("an unset INBOUND_RECEIVING_MCP_ENDPOINT must stay empty (= client disabled, fail-open), got %q", cfg.InboundReceiving.Endpoint)
	}
	if cfg.InboundStaleReceiptAge != 0 {
		t.Errorf("an unset INBOUND_STALE_RECEIPT_AGE must stay 0 (no invented threshold), got %v", cfg.InboundStaleReceiptAge)
	}
}

func TestLoad_InboundReceiving_ReadsEndpointAndStaleAge(t *testing.T) {
	const url = "http://inbound-receiving-mcp.warehouse-systems.svc.cluster.local:8090/mcp"
	t.Setenv("INBOUND_RECEIVING_MCP_ENDPOINT", url)
	t.Setenv("INBOUND_STALE_RECEIPT_AGE", "6h")
	cfg := mustLoad(t)
	if cfg.InboundReceiving.Endpoint != url {
		t.Errorf("endpoint = %q, want %q", cfg.InboundReceiving.Endpoint, url)
	}
	if cfg.InboundStaleReceiptAge != 6*time.Hour {
		t.Errorf("stale age = %v, want 6h", cfg.InboundStaleReceiptAge)
	}
}

func TestLoad_InboundStaleReceiptAge_InvalidIsNotConfigured(t *testing.T) {
	for _, raw := range []string{"soon", "-1h", "0s"} {
		t.Setenv("INBOUND_STALE_RECEIPT_AGE", raw)
		if got := mustLoad(t).InboundStaleReceiptAge; got != 0 {
			t.Errorf("INBOUND_STALE_RECEIPT_AGE=%q must fall back to 0 (not configured), got %v", raw, got)
		}
	}
}

func TestLoad_WarehousePlanning_DefaultsToNotConfigured(t *testing.T) {
	t.Setenv("WAREHOUSE_PLANNING_MCP_ENDPOINT", "")
	t.Setenv("CAPACITY_OUTLOOK_HORIZON", "")

	cfg := mustLoad(t)

	if cfg.WarehousePlanning.Endpoint != "" {
		t.Errorf("an unset endpoint must stay empty (= not configured), got %q", cfg.WarehousePlanning.Endpoint)
	}
	if cfg.CapacityOutlookHorizon != 8*time.Hour {
		t.Errorf("default horizon = %v, want 8h", cfg.CapacityOutlookHorizon)
	}
}

func TestLoad_WarehousePlanning_ReadsEndpointAndHorizon(t *testing.T) {
	t.Setenv("WAREHOUSE_PLANNING_MCP_ENDPOINT", "http://warehouse-planning-mcp.apps.svc.cluster.local:8090/mcp")
	t.Setenv("CAPACITY_OUTLOOK_HORIZON", "4h30m")

	cfg := mustLoad(t)

	if cfg.WarehousePlanning.Endpoint != "http://warehouse-planning-mcp.apps.svc.cluster.local:8090/mcp" {
		t.Errorf("endpoint = %q", cfg.WarehousePlanning.Endpoint)
	}
	if cfg.CapacityOutlookHorizon != 4*time.Hour+30*time.Minute {
		t.Errorf("horizon = %v, want 4h30m", cfg.CapacityOutlookHorizon)
	}
}

func TestLoad_CapacityOutlookHorizon_InvalidFallsBackToDefault(t *testing.T) {
	for _, bad := range []string{"soon", "-1h", "0s"} {
		t.Setenv("CAPACITY_OUTLOOK_HORIZON", bad)
		if got := mustLoad(t).CapacityOutlookHorizon; got != 8*time.Hour {
			t.Errorf("horizon for %q = %v, want the 8h default", bad, got)
		}
	}
}

func TestLoad_PathTargets_PlanningFieldsAreOptionalAndNeverDefaulted(t *testing.T) {
	t.Setenv("DAILY_BRIEF_PATH_TARGETS", `[
	  {"siteCode":"SIM1","pathId":"pick-zone-a","processPath":"PICK","buildingId":"sim1","shiftId":"s1",
	   "planningPathId":"tote-path","unitsPerOrder":2.5,"packagesPerOrder":1.2},
	  {"siteCode":"SIM1","pathId":"pack-zone-a","processPath":"PACK","buildingId":"sim1","shiftId":"s1"}
	]`)

	targets := mustLoad(t).PathTargets

	if len(targets) != 2 {
		t.Fatalf("targets = %+v", targets)
	}
	full := targets[0]
	if full.PlanningPathId != "tote-path" || full.UnitsPerOrder == nil || *full.UnitsPerOrder != 2.5 || full.PackagesPerOrder == nil || *full.PackagesPerOrder != 1.2 {
		t.Errorf("planning fields not parsed: %+v", full)
	}
	bare := targets[1]
	if bare.PlanningPathId != "" || bare.UnitsPerOrder != nil || bare.PackagesPerOrder != nil {
		t.Errorf("unset planning fields must stay unset, not defaulted: %+v", bare)
	}
}

func TestLoad_DefaultPathTarget_HasNoPlanningBinding(t *testing.T) {
	t.Setenv("DAILY_BRIEF_PATH_TARGETS", "")

	for _, tg := range mustLoad(t).PathTargets {
		if tg.PlanningPathId != "" || tg.UnitsPerOrder != nil || tg.PackagesPerOrder != nil {
			t.Errorf("the built-in default target must not invent a planning binding: %+v", tg)
		}
	}
}

func TestLoad_PathTargets_UnsetUsesDefault(t *testing.T) {
	t.Setenv("DAILY_BRIEF_PATH_TARGETS", "")

	targets := mustLoad(t).PathTargets

	if len(targets) != len(defaultPathTargets) || targets[0].PathId != defaultPathTargets[0].PathId {
		t.Errorf("unset DAILY_BRIEF_PATH_TARGETS must use the built-in default, got %+v", targets)
	}
}

// A set-but-unparseable DAILY_BRIEF_PATH_TARGETS is an operator error. It
// must fail startup with a clear config error, never silently fall back to
// the built-in default target (which would hide the misconfiguration).
func TestLoad_PathTargets_MalformedJSON_IsAConfigError(t *testing.T) {
	for _, bad := range []string{
		`not json`,
		`[{"siteCode":"WH1",`,
		`{"siteCode":"WH1"}`, // an object, not the required array
	} {
		t.Setenv("DAILY_BRIEF_PATH_TARGETS", bad)

		_, err := Load()
		if err == nil {
			t.Errorf("Load() with DAILY_BRIEF_PATH_TARGETS=%q: expected an error, got nil", bad)
			continue
		}
		if !strings.Contains(err.Error(), "DAILY_BRIEF_PATH_TARGETS") {
			t.Errorf("error for %q must name the offending variable, got: %v", bad, err)
		}
	}
}

// An explicitly empty target list ("[]", or JSON null) is a set value that
// monitors nothing: an operator mistake, or an intent the daily brief cannot
// honour silently. It must fail startup, name the variable and say how to
// get the default (unset it) -- never fall back to the default target.
func TestLoad_PathTargets_EmptyList_IsAConfigError(t *testing.T) {
	for _, empty := range []string{`[]`, ` [ ] `, "[\n]", `null`} {
		t.Setenv("DAILY_BRIEF_PATH_TARGETS", empty)

		_, err := Load()
		if err == nil {
			t.Errorf("Load() with DAILY_BRIEF_PATH_TARGETS=%q: expected an error, got nil", empty)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, "DAILY_BRIEF_PATH_TARGETS") {
			t.Errorf("error for %q must name the offending variable, got: %v", empty, err)
		}
		if !strings.Contains(msg, "unset") {
			t.Errorf("error for %q must say how to get the default (unset the variable), got: %v", empty, err)
		}
	}
}

func TestLoad_NetworkInventoryPlanning_DefaultsToNotConfigured(t *testing.T) {
	t.Setenv("NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT", "")
	if got := mustLoad(t).NetworkInventoryPlanning.Endpoint; got != "" {
		t.Errorf("an unset endpoint must stay empty (= not configured), got %q", got)
	}
}

func TestLoad_NetworkInventoryPlanning_ReadsEndpoint(t *testing.T) {
	t.Setenv("NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT", "http://network-inventory-planning-mcp.apps.svc.cluster.local:8090/mcp")
	want := "http://network-inventory-planning-mcp.apps.svc.cluster.local:8090/mcp"
	if got := mustLoad(t).NetworkInventoryPlanning.Endpoint; got != want {
		t.Errorf("endpoint = %q, want %q", got, want)
	}
}

func TestLoad_ReturnsProcessing_DefaultsToNotConfigured(t *testing.T) {
	t.Setenv("RETURNS_PROCESSING_MCP_ENDPOINT", "")
	if got := mustLoad(t).ReturnsProcessing.Endpoint; got != "" {
		t.Errorf("an unset endpoint must stay empty (= not configured), got %q", got)
	}
}

func TestLoad_ReturnsProcessing_ReadsEndpoint(t *testing.T) {
	t.Setenv("RETURNS_PROCESSING_MCP_ENDPOINT", "http://returns-processing-mcp.apps.svc.cluster.local:8090/mcp")
	want := "http://returns-processing-mcp.apps.svc.cluster.local:8090/mcp"
	if got := mustLoad(t).ReturnsProcessing.Endpoint; got != want {
		t.Errorf("endpoint = %q, want %q", got, want)
	}
}

func TestLoad_ExceptionManagement_DefaultsToNotConfigured(t *testing.T) {
	t.Setenv("EXCEPTION_MANAGEMENT_MCP_ENDPOINT", "")
	if got := mustLoad(t).ExceptionManagement.Endpoint; got != "" {
		t.Errorf("an unset endpoint must stay empty (= not configured), got %q", got)
	}
}

func TestLoad_ExceptionManagement_ReadsEndpoint(t *testing.T) {
	t.Setenv("EXCEPTION_MANAGEMENT_MCP_ENDPOINT", "http://exception-management-mcp.apps.svc.cluster.local:8090/mcp")
	want := "http://exception-management-mcp.apps.svc.cluster.local:8090/mcp"
	if got := mustLoad(t).ExceptionManagement.Endpoint; got != want {
		t.Errorf("endpoint = %q, want %q", got, want)
	}
}

// TestLoad_NetworkFleetEndpoints_DefaultAndRead covers the twelve ADR-0025
// upstream endpoints: unset means not configured, and a set value reaches
// its config field verbatim.
func TestLoad_NetworkFleetEndpoints_DefaultAndRead(t *testing.T) {
	cases := map[string]struct {
		env  string
		read func(Config) string
	}{
		"CUSTOMER_ORDERING_MCP_ENDPOINT":       {"CUSTOMER_ORDERING_MCP_ENDPOINT", func(c Config) string { return c.CustomerOrdering.Endpoint }},
		"DELIVERY_PROMISE_MCP_ENDPOINT":        {"DELIVERY_PROMISE_MCP_ENDPOINT", func(c Config) string { return c.DeliveryPromise.Endpoint }},
		"LAST_MILE_DELIVERY_MCP_ENDPOINT":      {"LAST_MILE_DELIVERY_MCP_ENDPOINT", func(c Config) string { return c.LastMileDelivery.Endpoint }},
		"LINEHAUL_TRANSPORTATION_MCP_ENDPOINT": {"LINEHAUL_TRANSPORTATION_MCP_ENDPOINT", func(c Config) string { return c.LinehaulTransportation.Endpoint }},
		"NODE_PERFORMANCE_MCP_ENDPOINT":        {"NODE_PERFORMANCE_MCP_ENDPOINT", func(c Config) string { return c.NodePerformance.Endpoint }},
		"NODE_TOPOLOGY_MCP_ENDPOINT":           {"NODE_TOPOLOGY_MCP_ENDPOINT", func(c Config) string { return c.NodeTopology.Endpoint }},
		"OFFER_AVAILABILITY_MCP_ENDPOINT":      {"OFFER_AVAILABILITY_MCP_ENDPOINT", func(c Config) string { return c.OfferAvailability.Endpoint }},
		"ORDER_SOURCING_MCP_ENDPOINT":          {"ORDER_SOURCING_MCP_ENDPOINT", func(c Config) string { return c.OrderSourcing.Endpoint }},
		"SHIPPING_AND_TRACKING_MCP_ENDPOINT":   {"SHIPPING_AND_TRACKING_MCP_ENDPOINT", func(c Config) string { return c.ShippingAndTracking.Endpoint }},
		"VENDOR_CONNECTIVITY_MCP_ENDPOINT":     {"VENDOR_CONNECTIVITY_MCP_ENDPOINT", func(c Config) string { return c.VendorConnectivity.Endpoint }},
		"SELLER_INBOUND_MCP_ENDPOINT":          {"SELLER_INBOUND_MCP_ENDPOINT", func(c Config) string { return c.SellerInbound.Endpoint }},
		"TASK_INTERLEAVING_MCP_ENDPOINT":       {"TASK_INTERLEAVING_MCP_ENDPOINT", func(c Config) string { return c.TaskInterleaving.Endpoint }},
		"PICK_FACE_REPLENISHMENT_MCP_ENDPOINT": {"PICK_FACE_REPLENISHMENT_MCP_ENDPOINT", func(c Config) string { return c.PickFaceReplenishment.Endpoint }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv(tc.env, "")
			if got := tc.read(mustLoad(t)); got != "" {
				t.Errorf("an unset endpoint must stay empty (= not configured), got %q", got)
			}
			want := "http://" + name + ".example:8090/mcp"
			t.Setenv(tc.env, want)
			if got := tc.read(mustLoad(t)); got != want {
				t.Errorf("endpoint = %q, want %q", got, want)
			}
		})
	}
}

// TestLoad_YardEndpoints_OffByDefaultAndRead covers the two ADR-0032 yard
// upstream endpoints: unset means not configured (the yard is OFF), and a
// set value reaches its config field verbatim.
func TestLoad_YardEndpoints_OffByDefaultAndRead(t *testing.T) {
	cases := map[string]func(Config) string{
		"DOCK_SCHEDULING_MCP_ENDPOINT": func(c Config) string { return c.DockScheduling.Endpoint },
		"YARD_MANAGEMENT_MCP_ENDPOINT": func(c Config) string { return c.YardManagement.Endpoint },
	}
	for env, read := range cases {
		t.Run(env, func(t *testing.T) {
			t.Setenv(env, "")
			if got := read(mustLoad(t)); got != "" {
				t.Errorf("an unset endpoint must stay empty (= not configured), got %q", got)
			}
			want := "http://" + env + ".example:8090/mcp"
			t.Setenv(env, want)
			if got := read(mustLoad(t)); got != want {
				t.Errorf("endpoint = %q, want %q", got, want)
			}
		})
	}
}

// TestLoad_DefaultToolAllowListNamesNoYardTool: ADR 0032 leaves the
// default reasoner allow-list unchanged, so the yard stays invisible to the
// model until an operator lists its read tools.
func TestLoad_DefaultToolAllowListNamesNoYardTool(t *testing.T) {
	t.Setenv("LLM_TOOL_ALLOWLIST", "")
	for _, entry := range mustLoad(t).LLM.ToolAllowList {
		if strings.HasPrefix(entry, "dock-scheduling/") || strings.HasPrefix(entry, "yard-management/") {
			t.Errorf("the default allow-list must name no yard tool, got %q", entry)
		}
	}
}

func TestLoad_Act_UnsetIsNotConfiguredWithDefaultTTL(t *testing.T) {
	t.Setenv("WES_WORK_PLANNING_A2A_URL", "")
	t.Setenv("APPROVAL_SIGNING_KEY", "")
	t.Setenv("APPROVAL_TTL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Act.WorkPlanningA2AURL != "" || cfg.Act.SigningKey != "" || cfg.Act.TokenTTL != 5*time.Minute {
		t.Fatalf("Act = %+v, want unset URL/key and a 5m TTL", cfg.Act)
	}
}

func TestLoad_Act_ReadsEnv(t *testing.T) {
	t.Setenv("WES_WORK_PLANNING_A2A_URL", "http://wes-work-planning-a2a.ns.svc.cluster.local:8093/")
	t.Setenv("APPROVAL_SIGNING_KEY", "0123456789abcdef0123456789abcdef")
	t.Setenv("APPROVAL_TTL", "90s")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Act.WorkPlanningA2AURL != "http://wes-work-planning-a2a.ns.svc.cluster.local:8093/" || cfg.Act.SigningKey == "" || cfg.Act.TokenTTL != 90*time.Second {
		t.Fatalf("Act = %+v", cfg.Act)
	}
}

func TestLoad_Act_MalformedTTLIsAStartupError(t *testing.T) {
	for _, bad := range []string{"soon", "-5m", "0s", "5"} {
		t.Setenv("APPROVAL_TTL", bad)
		if _, err := Load(); err == nil {
			t.Errorf("APPROVAL_TTL=%q: Load succeeded, want an error (rejected, never defaulted)", bad)
		}
	}
}

func TestLoad_ExceptionManagementA2AURL_UnsetMeansDisabled(t *testing.T) {
	t.Setenv("EXCEPTION_MANAGEMENT_A2A_URL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ExceptionManagementA2AURL != "" {
		t.Fatalf("ExceptionManagementA2AURL = %q, want empty (lookup disabled)", cfg.ExceptionManagementA2AURL)
	}
}

func TestLoad_ExceptionManagementA2AURL_ReadsAValidURL(t *testing.T) {
	for _, want := range []string{
		"http://exception-management-a2a.warehouse-systems.svc.cluster.local:8093/",
		"https://warehouse.example.com/api/a2a/exception-management",
		"http://localhost:8000/api/a2a/exception-management/",
	} {
		t.Setenv("EXCEPTION_MANAGEMENT_A2A_URL", want)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("%q: Load: %v", want, err)
		}
		if cfg.ExceptionManagementA2AURL != want {
			t.Errorf("ExceptionManagementA2AURL = %q, want %q", cfg.ExceptionManagementA2AURL, want)
		}
	}
}

func TestLoad_ExceptionManagementA2AURL_MalformedIsAStartupError(t *testing.T) {
	for _, bad := range []string{
		"exception-management-a2a:8093", "/api/a2a/exception-management", "ftp://exception-management/", "http://",
		"https:///path", "://x", "not a url", " http://exception-management/", "http://bad host/", "//exception-management/",
	} {
		t.Setenv("EXCEPTION_MANAGEMENT_A2A_URL", bad)
		_, err := Load()
		if err == nil {
			t.Errorf("EXCEPTION_MANAGEMENT_A2A_URL=%q: Load succeeded, want a startup error (never silently disabled)", bad)
			continue
		}
		if !strings.Contains(err.Error(), "EXCEPTION_MANAGEMENT_A2A_URL") {
			t.Errorf("%q: error %q does not name the variable", bad, err)
		}
	}
}

func TestLoad_WorkforceManagementA2AURL_UnsetMeansOff(t *testing.T) {
	t.Setenv("WORKFORCE_MANAGEMENT_A2A_URL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.WorkforceManagementA2AURL != "" {
		t.Fatalf("WorkforceManagementA2AURL = %q, want empty (labor reallocation off)", cfg.WorkforceManagementA2AURL)
	}
}

func TestLoad_WorkforceManagementA2AURL_ReadsAValidURL(t *testing.T) {
	for _, want := range []string{
		"http://workforce-management-a2a.warehouse-systems.svc.cluster.local:8093/",
		"https://warehouse.example.com/api/a2a/workforce-management",
	} {
		t.Setenv("WORKFORCE_MANAGEMENT_A2A_URL", want)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("%q: Load: %v", want, err)
		}
		if cfg.WorkforceManagementA2AURL != want {
			t.Errorf("WorkforceManagementA2AURL = %q, want %q", cfg.WorkforceManagementA2AURL, want)
		}
	}
}

func TestLoad_WorkforceManagementA2AURL_MalformedIsAStartupError(t *testing.T) {
	for _, bad := range []string{"workforce-management-a2a:8093", "/api/a2a/workforce-management", "ftp://workforce-management/", "http://", "not a url"} {
		t.Setenv("WORKFORCE_MANAGEMENT_A2A_URL", bad)
		_, err := Load()
		if err == nil {
			t.Errorf("WORKFORCE_MANAGEMENT_A2A_URL=%q: Load succeeded, want a startup error (never silently disabled)", bad)
			continue
		}
		if !strings.Contains(err.Error(), "WORKFORCE_MANAGEMENT_A2A_URL") {
			t.Errorf("%q: error %q does not name the variable", bad, err)
		}
	}
}

func TestLoad_DockSchedulingA2AURL_UnsetMeansOff(t *testing.T) {
	t.Setenv("DOCK_SCHEDULING_A2A_URL", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DockSchedulingA2AURL != "" {
		t.Fatalf("DockSchedulingA2AURL = %q, want empty (the reschedule act off)", cfg.DockSchedulingA2AURL)
	}
}

func TestLoad_DockSchedulingA2AURL_ReadsAValidURL(t *testing.T) {
	for _, want := range []string{
		"http://dock-scheduling-a2a.warehouse-systems.svc.cluster.local:8093/",
		"https://warehouse.example.com/api/a2a/dock-scheduling",
	} {
		t.Setenv("DOCK_SCHEDULING_A2A_URL", want)
		cfg, err := Load()
		if err != nil {
			t.Fatalf("%q: Load: %v", want, err)
		}
		if cfg.DockSchedulingA2AURL != want {
			t.Errorf("DockSchedulingA2AURL = %q, want %q", cfg.DockSchedulingA2AURL, want)
		}
	}
}

func TestLoad_DockSchedulingA2AURL_MalformedIsAStartupError(t *testing.T) {
	for _, bad := range []string{"dock-scheduling-a2a:8093", "/api/a2a/dock-scheduling", "ftp://dock-scheduling/", "http://", "not a url"} {
		t.Setenv("DOCK_SCHEDULING_A2A_URL", bad)
		_, err := Load()
		if err == nil {
			t.Errorf("DOCK_SCHEDULING_A2A_URL=%q: Load succeeded, want a startup error (never silently disabled)", bad)
			continue
		}
		if !strings.Contains(err.Error(), "DOCK_SCHEDULING_A2A_URL") {
			t.Errorf("%q: error %q does not name the variable", bad, err)
		}
	}
}
