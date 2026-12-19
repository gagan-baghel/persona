package memoryapp

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestProvenanceTailTriggerAndPlaceRelation(t *testing.T) {
	projectA := qaPlace(proto.AssistantEntryPlaceProject, "qa-project-a")
	spaceWork := qaPlace(proto.AssistantEntryPlaceSpace, "qa-work")
	unstatedA := qaWhere(proto.AssistantEntryApplicabilityUnstated, []proto.AssistantEntryPlace{projectA}, nil)
	mainPlace := CurrentPlace(SystemPersona, "", "", "qa-main")
	leaderA := CurrentPlace(SystemPersona, "", "qa-project-a", "qa-leader-a")
	taskA := CurrentPlace(SystemPersona, "", "qa-project-a", "qa-task-1")
	leaderB := CurrentPlace(SystemPersona, "", "qa-project-b", "qa-leader-b")
	unlocated := CurrentPlace(SystemPersona, "", "", "")

	cases := []struct {
		name  string
		w     *proto.AssistantEntryWhere
		place [4]string
		main  bool
		want  string
	}{
		{"any never gets a tail", qaWhere("any", []proto.AssistantEntryPlace{projectA}, nil), mainPlace, true, ""},
		{"limited never gets a tail", qaWhere("limited", []proto.AssistantEntryPlace{projectA}, nil), mainPlace, true, ""},
		{"unstated without places", qaWhere("unstated", nil, nil), mainPlace, true, ""},
		{"same project is evidenced here", unstatedA, leaderA, false, ""},
		{"ancestor project covers its task", unstatedA, taskA, false, ""},
		{"ancestor space covers the session", qaWhere("unstated", []proto.AssistantEntryPlace{spaceWork}, nil), CurrentPlace(SystemPersona, "qa-work", "qa-project-a", "qa-task-1"), false, ""},
		{"main is above the evidence", unstatedA, mainPlace, true, " (from: qa-project-a)"},
		{"disjoint project gets a tail", unstatedA, leaderB, false, " (from: qa-project-a)"},
		{"unlocated session gets a tail", unstatedA, unlocated, false, " (from: qa-project-a)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ProvenanceTail(tc.w, tc.place, tc.main, "en"); got != tc.want {
				t.Fatalf("tail = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProvenanceTailNamesDedupAndLanguages(t *testing.T) {
	places := []proto.AssistantEntryPlace{
		qaPlace(proto.AssistantEntryPlaceProject, "qa-a"),
		qaPlace(proto.AssistantEntryPlaceProject, "qa-b"),
		qaPlace(proto.AssistantEntryPlaceProject, "qa-c"),
	}
	places[0].Name = "QA Project A"
	places[1].Name = "   "
	places[2].Name = "qa project a"
	w := qaWhere("unstated", places, nil)
	place := CurrentPlace(SystemPersona, "", "", "qa-main")
	if got := ProvenanceTail(w, place, true, "en"); got != " (from: QA Project A, qa-b)" {
		t.Fatalf("en tail = %q", got)
	}
	if got := ProvenanceTail(w, place, true, "zh-Hans"); got != "（出自：QA Project A、qa-b）" { // i18n-ignore
		t.Fatalf("zh tail = %q", got)
	}
	if got := ProvenanceTail(w, place, true, "ja"); got != "（出典：QA Project A、qa-b）" { // i18n-ignore
		t.Fatalf("ja tail = %q", got)
	}
}

func TestProvenanceBoundsDisplayOnly(t *testing.T) {
	var places []proto.AssistantEntryPlace
	for _, slug := range []string{"one", "two", "two", "three", "four", "five", "six"} {
		places = append(places, qaPlace(proto.AssistantEntryPlaceProject, slug))
	}
	w := qaWhere("unstated", places, nil)
	if got := ProvenanceTail(w, CurrentPlace(SystemPersona, "", "", "main"), true, "en"); got != " (from: one, two, three, four, five)" {
		t.Fatal(got)
	}
	if got := ProvenanceTail(w, CurrentPlace(SystemPersona, "", "six", "id"), false, "en"); got != "" {
		t.Fatal(got)
	}
}
