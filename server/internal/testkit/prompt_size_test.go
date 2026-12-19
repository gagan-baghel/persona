package testkit

import (
	"reflect"
	"testing"
)

func TestDecidePromptSizeUpdate(t *testing.T) {
	cases := []struct {
		name                        string
		baseline, current           map[string]int
		accept                      bool
		raised                      []string
		baselineTotal, currentTotal int
	}{
		{"all shrink", map[string]int{"a": 100, "b": 50}, map[string]int{"a": 90, "b": 40}, true, nil, 150, 130},
		{"a move: one rises, another falls by more", map[string]int{"a": 100, "b": 200}, map[string]int{"a": 110, "b": 150},
			true, []string{"a"}, 300, 260},
		{"one rises and the total grows", map[string]int{"a": 100, "b": 50}, map[string]int{"a": 160, "b": 50},
			false, []string{"a"}, 150, 210},
		{"a new key grows the total", map[string]int{"a": 100}, map[string]int{"a": 100, "c": 50}, false, nil, 100, 150},
		{"a removed key shrinks the total", map[string]int{"a": 100, "b": 50}, map[string]int{"a": 100}, true, nil, 150, 100},
		{"a move that keeps the total", map[string]int{"a": 100, "b": 100}, map[string]int{"a": 120, "b": 80},
			true, []string{"a"}, 200, 200},
		{"fixed prefixes stay out of the total", map[string]int{"a": 100, "fixed_prefix.main": 100}, map[string]int{"a": 90, "fixed_prefix.main": 90},
			true, nil, 100, 90},
		{"a new fixed prefix is added", map[string]int{"a": 100}, map[string]int{"a": 100, "fixed_prefix.main": 500},
			true, nil, 100, 100},
		{"a fixed prefix never grows, even by a move", map[string]int{"a": 100, "b": 100, "fixed_prefix.main": 150},
			map[string]int{"a": 60, "b": 110, "fixed_prefix.main": 160}, false, []string{"b", "fixed_prefix.main"}, 200, 170},
	}
	for _, c := range cases {
		verdict := DecidePromptSizeUpdate(c.baseline, c.current)
		if verdict.Accept != c.accept {
			t.Errorf("%s: accept = %v, want %v", c.name, verdict.Accept, c.accept)
		}
		if verdict.BaselineTotal != c.baselineTotal || verdict.CurrentTotal != c.currentTotal {
			t.Errorf("%s: totals = %d -> %d, want %d -> %d", c.name,
				verdict.BaselineTotal, verdict.CurrentTotal, c.baselineTotal, c.currentTotal)
		}
		var raised []string
		for _, r := range verdict.Raised {
			raised = append(raised, r.Key)
			if r.To <= r.From {
				t.Errorf("%s: raised entry %s must grow, got %d -> %d", c.name, r.Key, r.From, r.To)
			}
		}
		if !reflect.DeepEqual(raised, c.raised) {
			t.Errorf("%s: raised = %v, want %v", c.name, raised, c.raised)
		}
	}
}
