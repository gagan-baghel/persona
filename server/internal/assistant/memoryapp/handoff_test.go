package memoryapp

import (
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestHandoffRulesOn(t *testing.T) {
	for _, c := range []struct {
		applicability, handoff, want bool
	}{
		{false, false, false},
		{true, false, false},
		{false, true, false}, // Standing rules alone do not bypass the applicability gate.
		{true, true, true},
	} {
		if got := HandoffRulesOn(c.applicability, c.handoff); got != c.want {
			t.Errorf("HandoffRulesOn(%v, %v) = %v, want %v", c.applicability, c.handoff, got, c.want)
		}
	}
}

func TestUniqueProjectSlug(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []string
		want string
	}{
		{"none", nil, ""},
		{"empty values", []string{"", "  "}, ""},
		{"one", []string{"project-a"}, "project-a"},
		{"trimmed", []string{" project-a "}, "project-a"},
		{"same project through several dirs", []string{"project-a", "project-a"}, "project-a"},
		{"multiple distinct", []string{"project-a", "project-b"}, ""},
		{"empty beside one", []string{"", "project-a"}, "project-a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := UniqueProjectSlug(c.in); got != c.want {
				t.Fatalf("UniqueProjectSlug(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func handoffTestEntry(id string) proto.AssistantEntry {
	return proto.AssistantEntry{ID: proto.AssistantEntryID(id), Text: "text " + id}
}

func TestPartitionAndMergeHandoff(t *testing.T) {
	a, b, c, dup := handoffTestEntry("a"), handoffTestEntry("b"), handoffTestEntry("c"), handoffTestEntry("a")
	rules, facts := PartitionHandoff([]proto.AssistantEntry{a, b, c}, []string{"a", "c"})
	if got := []string{string(rules[0].ID), string(rules[1].ID)}; !reflect.DeepEqual(got, []string{"a", "c"}) {
		t.Fatalf("rules = %v", got)
	}
	if got := []string{string(facts[0].ID)}; !reflect.DeepEqual(got, []string{"b"}) {
		t.Fatalf("facts = %v", got)
	}
	merged := MergeHandoff([]proto.AssistantEntry{a, dup}, []proto.AssistantEntry{b}, []proto.AssistantEntry{c, a})
	var ids []string
	for _, e := range merged {
		ids = append(ids, string(e.ID))
	}
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("merged = %v, want %v", ids, want)
	}
	if got := MergeIDs([]string{"a", "b"}, []string{"b", "c"}, []string{"a"}); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("MergeIDs = %v", got)
	}
}

func TestEntryApplicableAndOnTopic(t *testing.T) {
	who := &proto.AssistantEntryWho{Mode: proto.AssistantEntryApplicabilityLimited, Executors: []string{"main", "leader"}}
	ext := proto.AssistantEntry{ID: proto.AssistantEntryID(ExtensionEntryIDPrefix + "rule"), Who: who}
	place := CurrentPlace(SystemPersona, "", "project-a", "todo-a")
	if !EntryApplicable(ext, false, place, false, "worker", time.Time{}, nil) {
		t.Fatal("switch off must keep the entry")
	}
	if EntryApplicable(ext, true, place, false, "worker", time.Time{}, nil) {
		t.Fatal("a main/leader-limited rule reached a worker")
	}
	if !EntryApplicable(ext, true, place, false, "leader", time.Time{}, nil) {
		t.Fatal("a leader-limited rule was hidden from a leader")
	}
	ledger := proto.AssistantEntry{ID: "entry-ledger", Who: who}
	if !EntryApplicable(ledger, true, place, false, "worker", time.Time{}, nil) {
		t.Fatal("the triple applies to extension entries only")
	}
	for _, c := range []struct {
		cats           []string
		known, topicOK bool
		topic          []string
		want           bool
	}{
		{[]string{"finance"}, true, true, []string{"finance"}, true},
		{[]string{"finance", "health"}, true, true, []string{"finance"}, false},
		{[]string{"finance"}, false, true, []string{"finance"}, false},
		{[]string{"finance"}, true, false, []string{"finance"}, false},
		{nil, true, true, []string{"finance"}, false},
	} {
		if got := OnTopic(c.cats, c.known, c.topicOK, c.topic); got != c.want {
			t.Errorf("OnTopic(%v, %v, %v, %v) = %v, want %v", c.cats, c.known, c.topicOK, c.topic, got, c.want)
		}
	}
}

func TestStandingBudgetForHandoffRules(t *testing.T) {
	tiers := []int{4096, 8192, 16384, 32768}
	for _, c := range []struct {
		stated, owner, want int
	}{
		// The default choice keeps the budgets from before it existed.
		{0, 4096, 4096}, {-1, 4096, 4096}, {1000, 4096, 1000}, {6144, 4096, 6144}, {8192, 4096, 8192}, {20000, 4096, 8192},
		{0, 8192, 8192}, {1000, 8192, 1000}, {8192, 8192, 8192}, {8193, 8192, 8192}, {20000, 8192, 8192},
		{0, 16384, 16384}, {1000, 16384, 1000}, {8192, 16384, 8192}, {12000, 16384, 12000}, {16384, 16384, 16384}, {1 << 30, 16384, 16384},
		{0, 32768, 32768}, {1000, 32768, 1000}, {16384, 32768, 16384}, {20000, 32768, 20000}, {32768, 32768, 32768}, {1 << 30, 32768, 32768},
		// Not a valid owner tier: the default, never another bound.
		{0, 0, 4096}, {0, -1, 4096}, {0, 5000, 4096}, {0, 24576, 4096}, {20000, 24576, 8192}, {0, 32769, 4096},
		{800, 4096, 800}, {8193, 4096, 8192}, {40000, 32768, 32768},
	} {
		if got := StandingBudget(c.stated, c.owner, 4096, 8192, tiers); got != c.want {
			t.Errorf("StandingBudget(%d, %d) = %d, want %d", c.stated, c.owner, got, c.want)
		}
	}
}
