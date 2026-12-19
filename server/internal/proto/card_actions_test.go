package proto

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// cardCase is a case of spec/fixtures/card-actions (#24104) as this package answers it: an Agent's card, a reply
// draft or a write-back, and the card the hub writes for it ({} for none).
type cardCase struct {
	Name  string `json:"name"`
	Input struct {
		Shape       string          `json:"shape"`
		Interaction json.RawMessage `json:"interaction"`
	} `json:"input"`
	Expected json.RawMessage `json:"expected"`
}

// Every Agent's card, reply draft and write-back of the shared table gets the class and the secondary actions it
// expects, as a card writes them (an Interaction in its own JSON, under card; none at all for {}); an Interaction read
// from that JSON writes the same JSON again (the card is worked out each time, never kept).
func TestTheCardsActionsAsTheTableSays(t *testing.T) {
	raw, err := os.ReadFile("../../../spec/fixtures/card-actions/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []cardCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range table.Cases {
		var card any
		switch c.Input.Shape {
		case "interaction":
			var ix Interaction
			if err := json.Unmarshal(c.Input.Interaction, &ix); err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			out, err := json.Marshal(ix)
			if err != nil {
				t.Fatal(err)
			}
			var written map[string]any
			_ = json.Unmarshal(out, &written)
			card = written["card"]
			var back Interaction
			if err := json.Unmarshal(out, &back); err != nil {
				t.Fatalf("%s: %v", c.Name, err)
			}
			if again, err := json.Marshal(back); err != nil || string(again) != string(out) {
				t.Errorf("%s: read back and written again, the card's JSON changes:\n%s\n%s", c.Name, out, again)
			}
		case "reply_draft":
			card = ReplyDraftCard()
		case "write_back":
			card = WriteBackCard()
		default:
			continue
		}
		n++
		var want, got any
		_ = json.Unmarshal(c.Expected, &want)
		if card == nil {
			card = map[string]any{}
		}
		b, _ := json.Marshal(card)
		_ = json.Unmarshal(b, &got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: card %s, want %s", c.Name, b, c.Expected)
		}
	}
	if n < 20 {
		t.Fatalf("only %d cases for this package", n)
	}
}
