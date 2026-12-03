package a2a

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The consumer-side contract with dock-scheduling's A2A agent (its ADR 0015).
//
// testdata/dock_scheduling_agent_card.json is a copy of the Agent Card that
// dock-scheduling's own code publishes (internal/adapters/inbound/a2a Card(),
// origin/develop b807f1a, serialised with the SDK's own JSON; the version
// field is a placeholder). The tests below hold what THIS client sends for
// the reschedule operation against that card: the skill id, its level, and
// every argument name.
//
// Pinned contracts are REFRESHED, never deleted: when dock-scheduling amends
// the skill, regenerate the file from its Card() (a throwaway test in a
// worktree of dock-scheduling origin/develop that json.MarshalIndent's
// Card(Config{AgentURL: ..., Version: "0.0.0-pinned"})) and let these tests
// say exactly which consumer-side assumption broke. A failing test here is a
// controller question, not a reason to delete the pin.

const dockCardPath = "testdata/dock_scheduling_agent_card.json"

type pinnedCard struct {
	Name            string          `json:"name"`
	SecuritySchemes json.RawMessage `json:"securitySchemes"`
	Skills          []struct {
		ID          string   `json:"id"`
		Description string   `json:"description"`
		Tags        []string `json:"tags"`
		Examples    []string `json:"examples"`
	} `json:"skills"`
}

func loadPinnedDockCard(t *testing.T) pinnedCard {
	t.Helper()
	raw, err := os.ReadFile(dockCardPath)
	if err != nil {
		t.Fatalf("read the pinned card: %v (pinned contracts are refreshed, never deleted)", err)
	}
	var c pinnedCard
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("the pinned card is not JSON: %v", err)
	}
	return c
}

func pinnedWriteSkill(t *testing.T) (description string, tags []string, examples []string) {
	t.Helper()
	c := loadPinnedDockCard(t)
	if c.Name != "dock-scheduling" {
		t.Fatalf("pinned card is for %q, want dock-scheduling", c.Name)
	}
	for _, s := range c.Skills {
		if s.ID == bookOrRescheduleSkill {
			return s.Description, s.Tags, s.Examples
		}
	}
	t.Fatalf("the pinned card has no skill %q (skills: %+v)", bookOrRescheduleSkill, c.Skills)
	return "", nil, nil
}

// sentRescheduleArgs runs the real client against the stand-in and returns
// the argument names it sent.
func sentRescheduleArgs(t *testing.T) []string {
	t.Helper()
	peer := newDockPeer(t, rescheduled)
	if _, err := NewDockClient(peer.URL, nil).RescheduleAppointment(context.Background(), dockReq); err != nil {
		t.Fatalf("RescheduleAppointment: %v", err)
	}
	seen := peer.seen()
	if len(seen) != 1 {
		t.Fatalf("peer saw %d requests", len(seen))
	}
	var names []string
	for k := range seen[0] {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func TestPinnedCardDeclaresTheSkillThisClientCallsAsAnL3Write(t *testing.T) {
	_, tags, _ := pinnedWriteSkill(t)
	has := func(tag string) bool {
		for _, x := range tags {
			if x == tag {
				return true
			}
		}
		return false
	}
	if !has("authority:L3") || !has("write") {
		t.Errorf("skill tags = %v, want write + authority:L3 (the level skillAuthority declares for the span)", tags)
	}
	if got := skillAuthority[bookOrRescheduleSkill]; got != "L3" {
		t.Errorf("skillAuthority[%s] = %q, want L3", bookOrRescheduleSkill, got)
	}
}

func TestPinnedCardDeclaresNoSecurityScheme(t *testing.T) {
	if s := loadPinnedDockCard(t).SecuritySchemes; len(s) != 0 && string(s) != "null" {
		t.Errorf("the pinned card declares security schemes %s: the fleet is unauthenticated (ADR 0006) and this client sends no credential", s)
	}
}

// Every argument name the client sends for operation=reschedule appears in the
// card's own description of that operation.
func TestPinnedCardDescribesEveryArgumentTheClientSends(t *testing.T) {
	description, _, _ := pinnedWriteSkill(t)
	for _, name := range sentRescheduleArgs(t) {
		if name == "operation" {
			if !strings.Contains(description, "operation=reschedule") {
				t.Errorf("the card no longer describes operation=reschedule")
			}
			continue
		}
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(description) {
			t.Errorf("argument %q is not named in the pinned card's description of %s", name, bookOrRescheduleSkill)
		}
	}
}

// The card's own reschedule example uses only names the stand-in (dock-scheduling's
// strict decoder) knows, and the arguments it treats as the minimum are all sent.
func TestPinnedCardExampleAgreesWithTheClient(t *testing.T) {
	_, _, examples := pinnedWriteSkill(t)
	sent := map[string]bool{}
	for _, n := range sentRescheduleArgs(t) {
		sent[n] = true
	}
	var found bool
	for _, ex := range examples {
		var e struct {
			Skill     string         `json:"skill"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(ex), &e); err != nil {
			t.Fatalf("card example is not JSON: %v", err)
		}
		if e.Arguments["operation"] != "reschedule" {
			continue
		}
		found = true
		if e.Skill != bookOrRescheduleSkill {
			t.Errorf("the reschedule example names skill %q", e.Skill)
		}
		for k := range e.Arguments {
			if !rescheduleArgNames[k] {
				t.Errorf("the card's own reschedule example uses %q, which the stand-in (and so this client's contract) does not know", k)
			}
		}
		for _, must := range []string{"operation", "idempotencyKey", "appointmentId", "windowStart", "windowEnd"} {
			if _, ok := e.Arguments[must]; !ok || !sent[must] {
				t.Errorf("argument %q: in the card example=%t, sent by the client=%t", must, ok, sent[must])
			}
		}
	}
	if !found {
		t.Error("the pinned card carries no reschedule example")
	}
}

// The client sends nothing that belongs to the OTHER operation: dock-scheduling
// refuses those (never ignores them), and a reschedule never books.
func TestClientSendsNothingOfTheBookOperation(t *testing.T) {
	bookOnly := []string{"direction", "carrier", "carrierScac", "asnNumbers", "cptId", "shipmentRefs", "expectedSealNumber"}
	sent := strings.Join(sentRescheduleArgs(t), ",")
	for _, name := range bookOnly {
		if strings.Contains(","+sent+",", ","+name+",") {
			t.Errorf("the client sends %q, an argument of operation=book", name)
		}
	}
	description, _, _ := pinnedWriteSkill(t)
	if !strings.Contains(description, "An argument of the other operation is refused, never ignored") {
		t.Error("the card no longer says an argument of the other operation is refused: re-read the peer's ADR 0015 before trusting this test")
	}
	if !strings.Contains(description, "idempotencyKey") || !strings.Contains(description, "(1..128 printable ASCII characters)") {
		t.Error("the card no longer states the idempotencyKey shape; the derived key's length is checked against it")
	}
}
