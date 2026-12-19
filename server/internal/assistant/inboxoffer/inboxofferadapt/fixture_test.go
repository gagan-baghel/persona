package inboxofferadapt_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/inboxoffer/inboxofferadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/jsonsubset"
	"github.com/nwverse/persona/server/internal/proto"
)

// The shared cases (spec/fixtures/inbox-offers) are what every client draws: the adapter must write each expected value
// from each input, and what it writes holds to schema/wire/inbox-offers.schema.json.

func fixture[T any](t *testing.T, name string) []T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "spec", "fixtures", "inbox-offers", name))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int
		Cases   []T
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&doc); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if len(doc.Cases) == 0 {
		t.Fatalf("%s has no cases", name)
	}
	return doc.Cases
}

// holds fails the test unless got is want as JSON and holds to the schema's definition def.
func holds(t *testing.T, name, def string, got any, want json.RawMessage) {
	t.Helper()
	out, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var gotVal, wantVal any
	if err := json.Unmarshal(out, &gotVal); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &wantVal); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotVal, wantVal) {
		t.Errorf("%s: wrote %s\nwant %s", name, out, want)
	}
	schemaRaw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "..", "schema", "wire", "inbox-offers.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := jsonsubset.Compile(schemaRaw)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonsubset.Decode(out)
	if err != nil {
		t.Fatal(err)
	}
	schema, _ := root["$defs"].(map[string]any)[def].(map[string]any)
	if schema == nil {
		t.Fatalf("no definition %s", def)
	}
	if problem := jsonsubset.ValidateAt(root, schema, v, "$", 0); problem != "" {
		t.Errorf("%s: %s breaks the schema: %s", name, out, problem)
	}
}

func TestItemOffersAreTheSharedCases(t *testing.T) {
	type itemCase struct {
		Name  string
		Input struct {
			Channel     string
			Done        bool
			Suggestion  string
			Handback    bool
			Quarantined bool
			PolicyRoute string `json:"policy_route"`
		}
		Expected struct{ Offers json.RawMessage }
	}
	for _, c := range fixture[itemCase](t, "items.json") {
		var r inboxofferadapt.Reply
		switch c.Input.Channel {
		case "connector":
			r.Connector(true)
		case "connector_closed":
			r.Connector(false)
		case "chat":
			r.Thread()
		case "mail":
			r.Mail()
		case "none":
		default:
			t.Fatalf("%s: channel %q", c.Name, c.Input.Channel)
		}
		if c.Input.Done {
			r.Done()
		}
		if c.Input.Suggestion != "" {
			r.Suggestion(c.Input.Suggestion, c.Input.Handback)
		}
		if c.Input.Quarantined {
			r.Quarantined()
		}
		r.Policy(c.Input.PolicyRoute)
		holds(t, c.Name, "InboxItemOffers", r.Offers(), c.Expected.Offers)
	}
}

func TestEveryItemOfferIsWritten(t *testing.T) {
	var r inboxofferadapt.Reply
	out, err := json.Marshal(r.Offers())
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"can_reply":false,"can_draft":false}` {
		t.Errorf("an item with no way back writes %s: both offers are always written, false included", out)
	}
}

func TestSuggestionActionsAreTheSharedCases(t *testing.T) {
	type suggestionCase struct {
		Name  string
		Input struct {
			Kind     string
			Handback bool
		}
		Expected struct{ Offers json.RawMessage }
	}
	seen := map[assistantwire.InboxSuggestionAction]bool{}
	for _, c := range fixture[suggestionCase](t, "suggestions.json") {
		got := inboxofferadapt.Suggestion(c.Input.Kind, c.Input.Handback)
		for _, a := range got.Actions {
			seen[a] = true
		}
		holds(t, c.Name, "InboxSuggestionOffers", got, c.Expected.Offers)
	}
	for _, a := range assistantwire.InboxSuggestionActions {
		if !seen[a] {
			t.Errorf("no case offers %q", a)
		}
	}
}

func TestHandoffOffersAreTheSharedCases(t *testing.T) {
	type handoffCase struct {
		Name  string
		Input struct {
			Lang             string
			AllConversations bool `json:"all_conversations"`
			Computers        []struct {
				Name     string
				Online   bool
				Sessions []proto.Session
			}
		}
		Expected struct{ Handoff json.RawMessage }
	}
	for _, c := range fixture[handoffCase](t, "handoff.json") {
		var h inboxofferadapt.Handoff
		for _, m := range c.Input.Computers {
			h.Computer(m.Name, m.Online, m.Sessions)
		}
		holds(t, c.Name, "InboxHandoffOffers", h.Offers(c.Input.Lang, c.Input.AllConversations), c.Expected.Handoff)
	}
}

func TestHandoffTargetsDoNotDependOnTheComputersOrder(t *testing.T) {
	one := []proto.Session{{MachineID: "machine_b", SessionID: "s1", Title: "B", State: proto.StateIdle}}
	two := []proto.Session{{MachineID: "machine_a", SessionID: "s1", Title: "A", State: proto.StateIdle}}
	var ab, ba inboxofferadapt.Handoff
	ab.Computer("A", true, two)
	ab.Computer("B", true, one)
	ba.Computer("B", true, one)
	ba.Computer("A", true, two)
	x, y := ab.Offers("en", false), ba.Offers("en", false)
	if !reflect.DeepEqual(x, y) || len(x.Targets) != 2 || x.Targets[0].Title != "A" {
		t.Errorf("the computers' order changed the targets: %+v and %+v", x.Targets, y.Targets)
	}
}
