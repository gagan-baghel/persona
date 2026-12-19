package projection

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Every task decision of the shared table (spec/fixtures/card-actions, #24104) gets the card it expects from its
// to-do's facts: the class, and the secondary actions in order ({} for no card).
func TestADecisionsCardAsTheTableSays(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(fixtures, "card-actions", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name  string `json:"name"`
			Input struct {
				Shape   string `json:"shape"`
				Facts   Facts  `json:"facts"`
				Expired bool   `json:"expired"`
			} `json:"input"`
			Expected json.RawMessage `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range table.Cases {
		if c.Input.Shape != "decision" {
			continue
		}
		n++
		var card any = map[string]any{}
		if got := DecisionCard(c.Input.Facts, c.Input.Expired); got != nil {
			card = got
		}
		b, _ := json.Marshal(card)
		var got, want any
		_ = json.Unmarshal(b, &got)
		_ = json.Unmarshal(c.Expected, &want)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: card %s, want %s", c.Name, b, c.Expected)
		}
	}
	if n < 8 {
		t.Fatalf("only %d decision cases", n)
	}
}
