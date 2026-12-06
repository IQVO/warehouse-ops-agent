// Package config loads warehouse-ops-agent's runtime configuration from the
// environment: one Streamable-HTTP endpoint per upstream bounded context
// (REST and MCP are unauthenticated fleet-wide — ADR 0006 — so there is no
// bearer-key pair to configure), plus this agent's own listen address and
// the set of process paths the daily brief (E3) monitors. It is
// deliberately dumb (env-var reads, defaults, no validation beyond
// presence, except that a malformed or empty DAILY_BRIEF_PATH_TARGETS is a
// load error) — the composition root (cmd/agent) decides what to do with a
// missing value.
package config

import (
	"fmt"
	"os"
	"time"
)

// UpstreamConfig is one upstream context's MCP connection info.
type UpstreamConfig struct {
	Endpoint string
}

// PathTarget identifies one process path the daily brief monitors, binding
// together each upstream context's own naming for "the same" path (see
// internal/domain/policy.PathTarget for why those names are not guaranteed
// equal across contexts). This is deployment-time configuration: which wes
// PathId corresponds to which fulfillment-execution queue and which
// workforce-management (building, shift, path) is an operational fact
// about the fleet, not something the agent can infer.
type PathTarget struct {
	SiteCode    string `json:"siteCode"`
	PathId      string `json:"pathId"`
	ProcessPath string `json:"processPath"`
	BuildingId  string `json:"buildingId"`
	ShiftId     string `json:"shiftId"`

	// PlanningPathId, UnitsPerOrder and PackagesPerOrder are OPTIONAL and
	// only used by the warehouse-planning capacity outlook (ADR 0013).
	// PlanningPathId is the process-path id registered in
	// warehouse-planning (a multi-step path such as PICK→REBIN→PACK; it is
	// not wes-work-planning's PathId, and the site code above is what
	// warehouse-planning calls `location`). UnitsPerOrder / PackagesPerOrder
	// are the workload conversion factors planning needs for UNIT / PACKAGE
	// steps. They are operational facts only the operator knows: there is
	// deliberately NO default for any of the three. An absent factor is not
	// sent, and planning's own missing-conversion-factor error then shows up
	// as the outlook's omitted reason. A pointer distinguishes "unset" from
	// an explicit (invalid) 0, which planning rejects.
	PlanningPathId   string   `json:"planningPathId,omitempty"`
	UnitsPerOrder    *float64 `json:"unitsPerOrder,omitempty"`
	PackagesPerOrder *float64 `json:"packagesPerOrder,omitempty"`
}

// defaultPathTargets mirrors the e2s-tests bootstrap scenario's single
// seeded path (see e2s-tests/features/bootstrap.feature), so the daily
// brief has a sensible default to synthesize against out of the box.
var defaultPathTargets = []PathTarget{
	{SiteCode: "WH1", PathId: "pick-zone-a", ProcessPath: "PICK", BuildingId: "wh1", ShiftId: "shift-1"},
}

// Config is warehouse-ops-agent's full runtime configuration.
type Config struct {
	// Addr is this agent's own listen address, for the daily-brief HTTP
	// and MCP inbound adapters (T4).
	Addr string

	WesWorkPlanning      UpstreamConfig
	FulfillmentExecution UpstreamConfig
	InventoryStorage     UpstreamConfig
	WorkforceManagement  UpstreamConfig
	FacilityLayout       UpstreamConfig

	// OrderManagement and LaborPerformance are the second-wave upstream
	// contexts whose MCP servers came online in a later fleet-wide wiring
	// pass (ADR 0007). Like the five above, an empty endpoint means
	// "skip this client". LaborPerformance has since graduated to consumed
	// by FlowBalanceAdvisory's labor-utilization correlation overlay
	// (ADR 0008 Phase 3); OrderManagement is consumed by the daily brief's
	// promise-health section (ADR 0024). ProcessPathManagement was removed
	// by ADR 0024 (gap A9) and RE-ADDED by ADR 0026, pinned to the
	// current three-tool registry (its surface grew get_cpt_schedule, an
	// actual ops signal): an empty endpoint means "not configured" and the
	// agent boots fail-open exactly as before.
	OrderManagement       UpstreamConfig
	LaborPerformance      UpstreamConfig
	ProcessPathManagement UpstreamConfig

	// WarehousePlanning is the third-wave upstream (ADR 0013). An empty
	// endpoint means "not configured": the composition root then builds no
	// client and no capacity outlook, and the daily brief is unchanged.
	WarehousePlanning UpstreamConfig

	// ProductMaster is product-master's read-only MCP server (ADR 0020),
	// PRODUCT_MASTER_MCP_ENDPOINT. An empty endpoint means "not configured":
	// the composition root builds no client and no master-data-gaps use
	// case (GET /master-data-gaps answers 503, find_master_data_gaps is not
	// registered) and nothing else changes -- the agent boots fail-open.
	ProductMaster UpstreamConfig

	// InboundReceiving is inbound-receiving's read-only MCP server (ADR
	// 0021), INBOUND_RECEIVING_MCP_ENDPOINT. An empty endpoint means "not
	// configured": the composition root builds no client and no inbound
	// outlook (GET /inbound-outlook answers 503, get_inbound_outlook is not
	// registered) and nothing else changes -- the agent boots fail-open.
	InboundReceiving UpstreamConfig

	// InboundStaleReceiptAge is the age past which an OPEN receipt counts as
	// stale in the inbound outlook (INBOUND_STALE_RECEIPT_AGE, a Go
	// duration). It is an operational fact only the operator knows, so
	// there is deliberately NO default: unset (or unparseable / non-positive)
	// is 0 and the outlook then reports the stale-receipt section as
	// "not configured" instead of inventing a threshold.
	InboundStaleReceiptAge time.Duration

	// NetworkInventoryPlanning is the fourth-wave upstream (ADR 0019). An
	// empty endpoint means "not configured": the composition root then
	// builds no client and no transfer watch, the three /transfer-watch
	// routes answer 503 and the three MCP tools are not registered.
	NetworkInventoryPlanning UpstreamConfig

	// SlottingOptimization is slotting-optimization's read-only MCP server
	// (ADR 0024), SLOTTING_OPTIMIZATION_MCP_ENDPOINT. An empty endpoint
	// means "not configured": the composition root builds no client and no
	// slot-plan watch, and the daily brief carries no slot-plan section --
	// the agent boots fail-open.
	SlottingOptimization UpstreamConfig

	// ReturnsProcessing is returns-processing's read-only MCP server,
	// RETURNS_PROCESSING_MCP_ENDPOINT. An empty endpoint means "not
	// configured": the composition root builds no client (fail-open); no
	// use case consumes it yet.
	ReturnsProcessing UpstreamConfig

	// ExceptionManagement is exception-management's read-only MCP server,
	// EXCEPTION_MANAGEMENT_MCP_ENDPOINT. An empty endpoint means "not
	// configured": the composition root builds no client (fail-open); no
	// use case consumes it yet.
	ExceptionManagement UpstreamConfig

	// The twelve ADR-0025 upstreams: the ten retail-network contexts
	// (customer-ordering, delivery-promise, last-mile-delivery,
	// linehaul-transportation, node-performance, node-topology,
	// offer-availability, order-sourcing, shipping-and-tracking,
	// vendor-connectivity) plus task-interleaving and
	// pick-face-replenishment on the WMS side. Each is a read-only MCP
	// server whose client is pinned to its published registry golden. An
	// empty endpoint means "not configured": the composition root builds
	// no client (fail-open, ADR 0023) and nothing else changes -- no use
	// case consumes any of them yet.
	CustomerOrdering       UpstreamConfig
	DeliveryPromise        UpstreamConfig
	LastMileDelivery       UpstreamConfig
	LinehaulTransportation UpstreamConfig
	NodePerformance        UpstreamConfig
	NodeTopology           UpstreamConfig
	OfferAvailability      UpstreamConfig
	OrderSourcing          UpstreamConfig
	ShippingAndTracking    UpstreamConfig
	VendorConnectivity     UpstreamConfig

	// SellerInbound is seller-inbound's read-only MCP server (its four
	// read tools), SELLER_INBOUND_MCP_ENDPOINT. Wired but not consumed by
	// any use case yet (ADR 0027); an empty endpoint means "not
	// configured" and no client is built (fail-open, ADR 0023).
	SellerInbound         UpstreamConfig
	TaskInterleaving      UpstreamConfig
	PickFaceReplenishment UpstreamConfig

	// DockScheduling and YardManagement are the two yard services' MCP
	// servers (DOCK_SCHEDULING_MCP_ENDPOINT, YARD_MANAGEMENT_MCP_ENDPOINT,
	// ADR 0032). Each server also publishes write tools; this agent's
	// clients wrap only the read ones. Wired but not consumed by any use
	// case yet; an empty endpoint (the default) means "not configured" and
	// no client is built (fail-open, ADR 0023), so the yard is OFF until an
	// operator sets the value.
	DockScheduling UpstreamConfig
	YardManagement UpstreamConfig

	// SlotPlanStaleAge is the approval age past which an Approved slot
	// plan with unexecuted moves is flagged in the daily brief's
	// slot-plan section (SLOT_PLAN_STALE_AGE, a Go duration; default
	// 24h). Unlike INBOUND_STALE_RECEIPT_AGE this HAS a default: a
	// day-old half-executed re-slot is the operational question the
	// section exists to answer, so an unset variable falls back to one
	// day rather than disabling the section.
	SlotPlanStaleAge time.Duration

	// CapacityOutlookHorizon is how far ahead the daily brief's
	// warehouse-planning capacity window extends from now
	// (CAPACITY_OUTLOOK_HORIZON, a Go duration; default 8h). It is a time
	// window, not a workload input; only meaningful when WarehousePlanning
	// is configured.
	CapacityOutlookHorizon time.Duration

	// OrderManagementRESTURL, InventoryStorageRESTURL,
	// WesWorkPlanningRESTURL, FulfillmentExecutionRESTURL are each
	// context's own plain REST base URL, used ONLY by the console-bff's
	// order-lifecycle fan-out (internal/adapters/outbound/restclient) --
	// a separate concern from the MCP upstreams above, which back the
	// daily-brief/flow-balance LLM-facing use cases. Local-dev defaults
	// mirror e2e-tests/env.sh's HTTP_PORT map exactly.
	OrderManagementRESTURL      string
	InventoryStorageRESTURL     string
	WesWorkPlanningRESTURL      string
	FulfillmentExecutionRESTURL string

	// *ReportsRESTURL are each context's ANALYTICS reader base URL, used
	// ONLY by the console-bff's WMS/WES dashboard fan-out
	// (GET /console/reports/wms and /wes). These point at each repo's
	// separate *-reports binary (order-reports, inventory-reports,
	// wes-reports, fulfillment-reports, workforce-reports,
	// facility-reports, labor-reports) -- a different process, backed by
	// a different analytical Postgres, from the OLTP REST URLs above.
	//
	// The local-dev defaults are a NEW port assignment, not an existing
	// fleet convention: every *-reports binary today defaults to the same
	// HTTP_ADDR=":8092" (which also collides with e2e-tests/env.sh's
	// INVENTORY_MCP_PORT), so running more than one locally already
	// requires per-service overrides. The 8101-8107 range below mirrors
	// env.sh's own 8081-8086 OLTP ordering shifted by +20, clear of the
	// existing 8081-8096 OLTP/MCP/agent range. Wiring these into
	// e2e-tests/env.sh and each repo's docker-compose.yml is deliberately
	// out of scope here -- see ADR-0003's Deferred section.
	OrderManagementReportsRESTURL      string
	InventoryStorageReportsRESTURL     string
	WesWorkPlanningReportsRESTURL      string
	FulfillmentExecutionReportsRESTURL string
	WorkforceManagementReportsRESTURL  string
	FacilityLayoutReportsRESTURL       string
	LaborPerformanceReportsRESTURL     string

	// PrometheusURL is the warehouse-infra Prometheus base URL, for the
	// telemetry-reader port's real implementation
	// (internal/adapters/outbound/telemetry.PrometheusReader).
	PrometheusURL string

	// LokiURL is the warehouse-infra Loki base URL, for the log-reader
	// port's real implementation
	// (internal/adapters/outbound/logs.LokiReader). Both PrometheusURL
	// and LokiURL power the runtime-signals report (GET
	// /runtime-signals) -- the runtime feedback loop into the fleet's
	// observability stack (Phase 5 Task 5.3 of the
	// harness-coverage-expansion plan). An empty value here means the
	// corresponding source is reported as unavailable in the report,
	// never a hard failure.
	LokiURL string

	// RuntimeSignalsNamespace is the k8s namespace runtime-signals'
	// Loki log query is scoped to.
	RuntimeSignalsNamespace string

	// RuntimeSignalsServices is the list of service names runtime-signals
	// reports on (their Istio destination_service_name / Loki app label).
	// Overridable via RUNTIME_SIGNALS_SERVICES (comma-separated); falls
	// back to the fleet's 8 backend bounded contexts.
	RuntimeSignalsServices []string

	// PathTargets is the set of process paths the daily brief (E3)
	// monitors. Overridable via DAILY_BRIEF_PATH_TARGETS (a JSON array
	// matching PathTarget's fields); falls back to defaultPathTargets only
	// when unset. A set-but-unparseable or empty (`[]`) value is a Load
	// error, so an operator mistake can never degrade to a default brief.
	PathTargets []PathTarget

	// LLM is the ADR 0004 reasoner configuration. LLM.Mode is validated
	// strictly by the composition root (policy.ParseLLMMode): an unknown
	// value is a startup error, never a silent "off". A non-off mode with
	// no API key is also a startup error, so a misconfigured cluster can
	// never quietly run without the model it was told to use.
	LLM LLMConfig

	// Act is the ADR-0027 human-confirmed write slice (opt-in).
	Act ActConfig

	// ExceptionManagementA2AURL is EXCEPTION_MANAGEMENT_A2A_URL, the base
	// URL of the exception-management A2A agent consulted, read-only and
	// advisory, when a release is proposed (ADR 0028). Empty (the default)
	// disables the lookup: proposals answer exceptionContext.status
	// "disabled" and behave exactly as before. A malformed value is a
	// startup error, never silently dropped.
	ExceptionManagementA2AURL string

	// WorkforceManagementA2AURL is WORKFORCE_MANAGEMENT_A2A_URL, the base
	// URL of the workforce-management A2A agent the labor-reallocation act
	// slice (ADR 0029, act slice #2) delegates assign_labor to. Empty (the
	// default) turns the feature off: both /labor-reallocation routes answer
	// 503 and no write adapter is built. A malformed value is a startup
	// error, never silently dropped. Setting it also requires
	// WORKFORCE_MANAGEMENT_MCP_ENDPOINT (the staffing reads behind the
	// proposals).
	WorkforceManagementA2AURL string

	// DockSchedulingA2AURL is DOCK_SCHEDULING_A2A_URL, the base URL of the
	// dock-scheduling A2A agent the yard-and-dock act slice (ADR 0035, act
	// slice #3) delegates book_or_reschedule_appointment
	// (operation=reschedule) to. Empty (the default) turns the act off: both
	// /yard-dock/reschedule routes answer 503 and no write adapter is built;
	// the read side (the brief, the token-less reschedule proposal) still
	// works from the MCP endpoints, which is the shadow stage. A malformed
	// value is a startup error, never silently dropped. Setting it also
	// requires DOCK_SCHEDULING_MCP_ENDPOINT (the dock reads behind the
	// proposals).
	DockSchedulingA2AURL string
}

// ActConfig configures the act slice (ADR 0027): the one human-confirmed
// write this agent can perform. It is opt-in — an empty WorkPlanningA2AURL
// leaves the act routes answering 503 and no write adapter is built.
type ActConfig struct {
	// WorkPlanningA2AURL is WES_WORK_PLANNING_A2A_URL, the base URL of the
	// wes-work-planning A2A agent (its card is discovered under it).
	WorkPlanningA2AURL string
	// SigningKey is APPROVAL_SIGNING_KEY, from a Kubernetes Secret. Never
	// logged. Empty means "generate an ephemeral key at startup", which is
	// only coherent with a single replica (the chart default). If set it
	// must be at least 32 bytes; the signer rejects a weak one at wiring.
	SigningKey string
	// TokenTTL is APPROVAL_TTL, how long a confirmation token lives.
	TokenTTL time.Duration
}

// LLMConfig configures the model-backed Reasoner (ADR 0004).
type LLMConfig struct {
	// Mode is the raw LLM_MODE value: off (default) | shadow | on.
	Mode string
	// APIKey is ANTHROPIC_API_KEY, from a Kubernetes Secret. Never logged.
	APIKey string
	// Model is LLM_MODEL; the adapter applies its own default when empty.
	Model string
	// BaseURL is LLM_BASE_URL, for tests/proxies; empty means the public API.
	BaseURL string
	// Timeout is LLM_TIMEOUT (Go duration), bounding one Reason call.
	Timeout time.Duration
	// ToolAllowList is LLM_TOOL_ALLOWLIST: comma-separated
	// "<upstream>/<tool>" entries the model may call. Defaults to the
	// read tools the deterministic flow-balance path already uses.
	ToolAllowList []string
	// ShadowSampleInterval is LLM_SHADOW_SAMPLE_INTERVAL (Go duration,
	// default 15m, at least 1m): how often the shadow-mode sampler
	// (ADR 0038) evaluates flow balance per path target and the daily
	// brief. Read in every mode; used only when Mode is shadow.
	ShadowSampleInterval time.Duration
}

// Load reads Config from the environment. Every field defaults to an empty
// string when its env var is unset; the composition root is responsible for
// deciding whether an empty endpoint/key means "skip this client" or "fail
// closed" for its use case. The one exception is a malformed or empty
// DAILY_BRIEF_PATH_TARGETS, which is returned as an error so the process
// fails at startup instead of silently running with the default target.
func Load() (Config, error) {
	pathTargets, err := loadPathTargets()
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		Addr: getenv("AGENT_ADDR", ":8095"),

		WesWorkPlanning: UpstreamConfig{
			Endpoint: getenv("WES_WORK_PLANNING_MCP_ENDPOINT", ""),
		},
		FulfillmentExecution: UpstreamConfig{
			Endpoint: getenv("FULFILLMENT_EXECUTION_MCP_ENDPOINT", ""),
		},
		InventoryStorage: UpstreamConfig{
			Endpoint: getenv("INVENTORY_STORAGE_MCP_ENDPOINT", ""),
		},
		WorkforceManagement: UpstreamConfig{
			Endpoint: getenv("WORKFORCE_MANAGEMENT_MCP_ENDPOINT", ""),
		},
		FacilityLayout: UpstreamConfig{
			Endpoint: getenv("FACILITY_LAYOUT_MCP_ENDPOINT", ""),
		},
		OrderManagement: UpstreamConfig{
			Endpoint: getenv("ORDER_MANAGEMENT_MCP_ENDPOINT", ""),
		},
		LaborPerformance: UpstreamConfig{
			Endpoint: getenv("LABOR_PERFORMANCE_MCP_ENDPOINT", ""),
		},
		ProcessPathManagement: UpstreamConfig{
			Endpoint: getenv("PROCESS_PATH_MANAGEMENT_MCP_ENDPOINT", ""),
		},
		WarehousePlanning: UpstreamConfig{
			Endpoint: getenv("WAREHOUSE_PLANNING_MCP_ENDPOINT", ""),
		},
		ProductMaster: UpstreamConfig{
			Endpoint: getenv("PRODUCT_MASTER_MCP_ENDPOINT", ""),
		},
		InboundReceiving: UpstreamConfig{
			Endpoint: getenv("INBOUND_RECEIVING_MCP_ENDPOINT", ""),
		},
		InboundStaleReceiptAge: loadDuration("INBOUND_STALE_RECEIPT_AGE", 0),
		NetworkInventoryPlanning: UpstreamConfig{
			Endpoint: getenv("NETWORK_INVENTORY_PLANNING_MCP_ENDPOINT", ""),
		},
		SlottingOptimization: UpstreamConfig{
			Endpoint: getenv("SLOTTING_OPTIMIZATION_MCP_ENDPOINT", ""),
		},
		ReturnsProcessing:      UpstreamConfig{Endpoint: getenv("RETURNS_PROCESSING_MCP_ENDPOINT", "")},
		ExceptionManagement:    UpstreamConfig{Endpoint: getenv("EXCEPTION_MANAGEMENT_MCP_ENDPOINT", "")},
		SlotPlanStaleAge:       loadDuration("SLOT_PLAN_STALE_AGE", defaultSlotPlanStaleAge),
		CapacityOutlookHorizon: loadDuration("CAPACITY_OUTLOOK_HORIZON", defaultCapacityOutlookHorizon),

		OrderManagementRESTURL:      getenv("ORDER_MANAGEMENT_REST_URL", "http://localhost:8086"),
		InventoryStorageRESTURL:     getenv("INVENTORY_STORAGE_REST_URL", "http://localhost:8082"),
		WesWorkPlanningRESTURL:      getenv("WES_WORK_PLANNING_REST_URL", "http://localhost:8083"),
		FulfillmentExecutionRESTURL: getenv("FULFILLMENT_EXECUTION_REST_URL", "http://localhost:8084"),

		PrometheusURL: getenv("PROMETHEUS_URL", ""),
		LokiURL:       getenv("LOKI_URL", ""),

		RuntimeSignalsNamespace: getenv("RUNTIME_SIGNALS_NAMESPACE", "warehouse-systems"),
		RuntimeSignalsServices:  loadRuntimeSignalsServices(),

		PathTargets: pathTargets,

		LLM: LLMConfig{
			Mode:          getenv("LLM_MODE", "off"),
			APIKey:        os.Getenv("ANTHROPIC_API_KEY"),
			Model:         os.Getenv("LLM_MODEL"),
			BaseURL:       os.Getenv("LLM_BASE_URL"),
			Timeout:       loadDuration("LLM_TIMEOUT", 8*time.Second),
			ToolAllowList: loadList("LLM_TOOL_ALLOWLIST", defaultLLMToolAllowList),
		},
	}
	loadNetworkFleetEndpoints(&cfg)
	loadReportsURLs(&cfg)
	if err = loadValidatedSettings(&cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// defaultCapacityOutlookHorizon is one shift: the capacity outlook looks
// 8 hours ahead unless CAPACITY_OUTLOOK_HORIZON says otherwise.
const defaultCapacityOutlookHorizon = 8 * time.Hour

// defaultSlotPlanStaleAge is one day: an Approved slot plan whose moves are
// still not fully executed a day after approval is flagged, unless
// SLOT_PLAN_STALE_AGE says otherwise.
const defaultSlotPlanStaleAge = 24 * time.Hour

// defaultLLMToolAllowList is exactly the read surface the deterministic
// flow-balance path consults, so shadow mode compares like with like. The
// wes-work-planning entries are the side-effect-free peek_* queries (L1, L2),
// never the event-publishing get_* commands (L3) the capability graph refuses
// (ADR 0040).
var defaultLLMToolAllowList = []string{
	"wes-work-planning/peek_backlog_telemetry",
	"wes-work-planning/peek_rebalance_recommendation",
	"workforce-management/get_staffing_gap",
	"fulfillment-execution/get_queue_status",
	"fulfillment-execution/diagnose_stuck_tasks",
}

// defaultApprovalTTL is how long a confirmation token lives when
// APPROVAL_TTL is unset: long enough for a human to read the evidence,
// short enough that a stale recommendation cannot be redeemed.
const defaultApprovalTTL = 5 * time.Minute

// loadAct reads the act-slice settings. Unlike loadDuration it REJECTS a
// malformed or non-positive APPROVAL_TTL: a mistyped confirmation lifetime
// must stop startup, not quietly become a different security parameter.
func loadAct() (ActConfig, error) {
	ttl := defaultApprovalTTL
	if raw := os.Getenv("APPROVAL_TTL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return ActConfig{}, fmt.Errorf("config: APPROVAL_TTL %q must be a positive Go duration (e.g. 5m)", raw)
		}
		ttl = d
	}
	return ActConfig{
		WorkPlanningA2AURL: getenv("WES_WORK_PLANNING_A2A_URL", ""),
		SigningKey:         os.Getenv("APPROVAL_SIGNING_KEY"),
		TokenTTL:           ttl,
	}, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
