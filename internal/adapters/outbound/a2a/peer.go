package a2a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/claudioed/warehouse-ops-agent/internal/application/errdesc"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"github.com/sony/gobreaker/v2"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/httpclient"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/authority"
	"github.com/claudioed/warehouse-ops-agent/internal/domain/controlenvelope"
	"github.com/claudioed/warehouse-ops-agent/internal/resilience"
)

// tracerName is the OTel instrumentation scope of the delegation spans.
const tracerName = "github.com/claudioed/warehouse-ops-agent/internal/adapters/outbound/a2a"

// skillAuthority is the authority level of every skill this agent may ask a
// peer for (contracts G1/G2): the level the PEER declares on its card. The
// three write skills are L3 (human-gated here, ADR 0027/0029/0035); the exception
// lookup is a read. A skill missing from this table is a programming error
// caught by TestEverySkillHasADeclaredAuthority.
var skillAuthority = map[string]string{
	releaseSkill:          authority.L3,
	assignLaborSkill:      authority.L3,
	bookOrRescheduleSkill: authority.L3,
	findExceptionsSkill:   authority.L1,
}

// wellKnownPath is the Agent Card discovery path (A2A spec); served by every
// agent in this fleet behind its Kong prefix as well as in-cluster.
const wellKnownPath = "/.well-known/agent-card.json"

// problem is the peer's RFC 7807-shaped in-band rejection (a business
// answer inside the message envelope, never a JSON-RPC error).
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Status int    `json:"status"`
}

// answer is a peer's decoded skill answer: exactly one of data or problem
// (the fleet's skill-answer envelope; wes-work-planning ADR-0046,
// exception-management's A2A adapter). data is left raw so each client
// decodes only the shape of the skill it called.
type answer struct {
	data    json.RawMessage
	problem *problem
}

// envelope is the wire form of the skill-answer envelope.
type envelope struct {
	Skill   string          `json:"skill"`
	Data    json.RawMessage `json:"data"`
	Problem *problem        `json:"problem"`
}

// peer is the shared transport of both clients: lazy Agent Card discovery,
// one SDK client cached per peer, one skill call per ask. unreachable is
// the port sentinel every transport or off-contract failure wraps, so each
// port keeps its own typed error and the application layer never sees A2A.
//
// The protocol client is resolved on first use and cached: boot must not
// depend on a peer being up (a cold cluster starts everything at once).
type peer struct {
	baseURL     string
	http        *http.Client
	unreachable error
	// breaker trips after BreakerFailures consecutive transport failures and
	// lets one probe through BreakerOpen later; now is the clock the envelope
	// is judged against (the tests fix it).
	breaker *gobreaker.CircuitBreaker[answer]
	now     func() time.Time

	mu     sync.Mutex
	client *a2aclient.Client
}

// newPeer builds the transport for the agent reachable at baseURL (trailing
// slashes normalized). A nil httpClient gets the repo's otelhttp-instrumented
// client (fitness-tested): the trace context crosses the A2A hop.
func newPeer(baseURL string, httpClient *http.Client, timeout time.Duration, unreachable error) *peer {
	if httpClient == nil {
		httpClient = httpclient.New(timeout)
	}
	return &peer{baseURL: strings.TrimRight(baseURL, "/"), http: httpClient, unreachable: unreachable,
		breaker: newPeerBreaker(BreakerInterval, BreakerOpen, "a2a-peer:"+baseURL), now: time.Now}
}

func (p *peer) fail(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{p.unreachable}, args...)...)
}

// ask sends one skill call ({"skill": ..., "arguments": ...} as a data
// part) and returns the decoded answer. Transport failures and answers that
// break the envelope contract wrap p.unreachable; a peer problem is
// returned in the answer for the caller to classify. Every ask runs under
// the goal's control envelope (ADR 0037): the span carries the goal id and
// the hop, the message metadata carries them with the deadline, and the
// hop limit, the deadline, the repeat guard and the peer breaker refuse
// a call before it reaches the wire.
func (p *peer) ask(ctx context.Context, skill string, args map[string]any) (answer, error) {
	env := EnvelopeFrom(ctx, p.now())
	hop := env.Hop // a refused delegation (hop limit reached) is spanned at the hop that refused it
	if env.Hop < controlenvelope.MaxHops {
		hop++
	}
	ctx, span := otel.Tracer(tracerName).Start(ctx, "a2a.skill "+skill,
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("a2a.skill", skill)),
		trace.WithAttributes(
			attribute.String(authority.AttrOperationName, authority.OpInvokeAgent),
			attribute.String(authority.AttrAgentName, authority.AgentName),
			attribute.String(authority.AttrAuthority, skillAuthority[skill]),
			attribute.String(controlenvelope.MetaGoalID, env.GoalID),
			attribute.Int(controlenvelope.MetaHop, hop),
		),
	)
	defer span.End()
	ans, err := p.doAsk(ctx, env, skill, args)
	if err != nil {
		span.SetStatus(codes.Error, errdesc.Describe(err))
	} else if ans.problem != nil {
		span.SetStatus(codes.Error, "peer_problem")
	}
	return ans, err
}

// doAsk is ask without the span: the envelope gates first, then the breaker
// wraps the wire call.
func (p *peer) doAsk(ctx context.Context, env *controlenvelope.Envelope, skill string, args map[string]any) (answer, error) {
	child, err := env.ForDelegation()
	if err != nil {
		return answer{}, p.fail("%v", err)
	}
	now := p.now()
	if child.Expired(now) {
		return answer{}, p.fail("%v", controlenvelope.ErrExpired)
	}
	key := controlenvelope.RepeatKey(p.baseURL, skill, args)
	if env.Seen(key) {
		return answer{}, p.fail("the same skill with the same arguments was already asked of this peer within the goal")
	}
	env.Record(key)
	ctx, cancel := resilience.CallTimeout(ctx, child.Remaining(now))
	defer cancel()
	msg := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewDataPart(map[string]any{"skill": skill, "arguments": args}))
	msg.Metadata = child.Metadata()
	ans, err := p.breaker.Execute(func() (answer, error) { return p.send(ctx, msg) })
	if errors.Is(err, gobreaker.ErrOpenState) {
		trace.SpanFromContext(ctx).SetAttributes(attribute.String(peerCircuitAttr, "open"))
		return answer{}, p.fail("peer circuit breaker open after %d consecutive failures", BreakerFailures)
	}
	return ans, err
}

// send is one message over the resolved protocol client.
func (p *peer) send(ctx context.Context, msg *a2a.Message) (answer, error) {
	client, err := p.resolve(ctx)
	if err != nil {
		return answer{}, err
	}
	resp, err := client.SendMessage(ctx, &a2a.SendMessageRequest{Message: msg})
	if err != nil {
		return answer{}, p.fail("SendMessage: %v", err)
	}
	agentMsg, ok := resp.(*a2a.Message)
	if !ok {
		return answer{}, p.fail("agent answered %T, want a message", resp)
	}
	if len(agentMsg.Parts) == 0 {
		return answer{}, p.fail("agent answer carries no parts")
	}
	data, ok := agentMsg.Parts[0].Content.(a2a.Data)
	if !ok {
		return answer{}, p.fail("agent answer part is %T, want data", agentMsg.Parts[0].Content)
	}
	raw, err := json.Marshal(data.Value)
	if err != nil {
		return answer{}, p.fail("decoding answer: %v", err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return answer{}, p.fail("answer is not the skill envelope: %v", err)
	}
	return answer{data: env.Data, problem: env.Problem}, nil
}

// resolve fetches the peer's Agent Card (once, cached) and builds the
// protocol client from it.
func (p *peer) resolve(ctx context.Context) (*a2aclient.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client != nil {
		return p.client, nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+wellKnownPath, nil)
	if err != nil {
		return nil, p.fail("building card request: %v", err)
	}
	res, err := p.http.Do(req)
	if err != nil {
		return nil, p.fail("fetching agent card: %v", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, p.fail("agent card fetch answered %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, p.fail("reading agent card: %v", err)
	}
	var card a2a.AgentCard
	if err := json.Unmarshal(body, &card); err != nil {
		return nil, p.fail("agent card is not valid JSON: %v", err)
	}
	// The SDK's JSON-RPC transport reuses OUR instrumented client, so the
	// SendMessage call is traced too, not only the card fetch above.
	client, err := a2aclient.NewFromCard(ctx, &card, a2aclient.WithJSONRPCTransport(p.http))
	if err != nil {
		return nil, p.fail("building client from card: %v", err)
	}
	p.client = client
	return client, nil
}
