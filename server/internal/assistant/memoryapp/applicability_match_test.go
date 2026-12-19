package memoryapp

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func qaPlace(kind proto.AssistantEntryPlaceKind, id string) proto.AssistantEntryPlace {
	return proto.AssistantEntryPlace{Kind: kind, ID: proto.AssistantEntryPlaceID(id)}
}

func qaWhere(mode proto.AssistantEntryApplicabilityMode, places, excluded []proto.AssistantEntryPlace) *proto.AssistantEntryWhere {
	return &proto.AssistantEntryWhere{Mode: mode, Places: places, Excluded: excluded}
}

func qaWho(mode proto.AssistantEntryApplicabilityMode, roles ...string) *proto.AssistantEntryWho {
	return &proto.AssistantEntryWho{Mode: mode, Executors: roles}
}

func qaWhen(mode proto.AssistantEntryApplicabilityMode, start string, end *proto.AssistantEntryWhenEnd) *proto.AssistantEntryWhen {
	return &proto.AssistantEntryWhen{Mode: mode, Start: start, End: end}
}

var qaNow = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func TestWhereAllowsPlaceLine(t *testing.T) {
	projectA := qaPlace(proto.AssistantEntryPlaceProject, "qa-project-a")
	projectB := qaPlace(proto.AssistantEntryPlaceProject, "qa-project-b")
	spaceWork := qaPlace(proto.AssistantEntryPlaceSpace, "qa-work")
	systemOld := qaPlace(proto.AssistantEntryPlaceSystem, "qa-old-system")
	systemCurrent := qaPlace(proto.AssistantEntryPlaceSystem, SystemPersona)
	taskOne := qaPlace(proto.AssistantEntryPlaceTask, "qa-task-1")
	limitedA := qaWhere(proto.AssistantEntryApplicabilityLimited, []proto.AssistantEntryPlace{projectA}, nil)
	limitedB := qaWhere(proto.AssistantEntryApplicabilityLimited, []proto.AssistantEntryPlace{projectB}, nil)

	cases := []struct {
		name  string
		where *proto.AssistantEntryWhere
		place [4]string
		main  bool
		want  bool
	}{
		{"main carries a subordinate project", limitedA, CurrentPlace(SystemPersona, "", "", "qa-main"), true, true},
		{"main carries a subordinate space", qaWhere("limited", []proto.AssistantEntryPlace{spaceWork}, nil), CurrentPlace(SystemPersona, "", "", "qa-main"), true, true},
		{"same project leader", limitedA, CurrentPlace(SystemPersona, "", "qa-project-a", "qa-leader-a"), false, true},
		{"other project leader", limitedA, CurrentPlace(SystemPersona, "", "qa-project-b", "qa-leader-b"), false, false},
		{"limited B does not match A", limitedB, CurrentPlace(SystemPersona, "", "qa-project-a", "qa-leader-a"), false, false},
		{"current system root matches", qaWhere("limited", []proto.AssistantEntryPlace{systemCurrent}, nil), CurrentPlace(SystemPersona, "", "qa-project-b", ""), false, true},
		{"external system only hides", qaWhere("limited", []proto.AssistantEntryPlace{systemOld}, nil), CurrentPlace(SystemPersona, "", "qa-project-a", ""), false, false},
		{"unknown current system fails open", limitedA, CurrentPlace("", "", "qa-project-a", ""), false, true},
		{"uncomparable project fails open", limitedA, CurrentPlace(SystemPersona, "qa-work", "", "qa-session"), false, true},
		{"task exact", qaWhere("limited", []proto.AssistantEntryPlace{taskOne}, nil), CurrentPlace(SystemPersona, "", "", "qa-task-1"), false, true},
		{"different known task hides", qaWhere("limited", []proto.AssistantEntryPlace{taskOne}, nil), CurrentPlace(SystemPersona, "", "", "qa-task-2"), false, false},
		{"unstated does not narrow", qaWhere("unstated", []proto.AssistantEntryPlace{projectA}, nil), CurrentPlace(SystemPersona, "", "qa-project-b", ""), false, true},
		{"any does not narrow", qaWhere("any", []proto.AssistantEntryPlace{projectA}, nil), CurrentPlace(SystemPersona, "", "qa-project-b", ""), false, true},
		{"empty limited list fails open", qaWhere("limited", nil, nil), CurrentPlace(SystemPersona, "", "qa-project-b", ""), false, true},
		{"project exclusion covers its task", qaWhere("unstated", nil, []proto.AssistantEntryPlace{projectA}), CurrentPlace(SystemPersona, "", "qa-project-a", "qa-task-9"), false, false},
		{"other project exclusion does not cover B", qaWhere("unstated", nil, []proto.AssistantEntryPlace{projectA}), CurrentPlace(SystemPersona, "", "qa-project-b", ""), false, true},
		{"lower project exclusion does not cover main", qaWhere("unstated", nil, []proto.AssistantEntryPlace{projectA}), CurrentPlace(SystemPersona, "", "", "qa-main"), true, true},
		{"main space alias exclusion", qaWhere("unstated", nil, []proto.AssistantEntryPlace{qaPlace(proto.AssistantEntryPlaceSpace, "main")}), CurrentPlace(SystemPersona, "", "", "qa-main"), true, false},
		{"main actual space exclusion", qaWhere("unstated", nil, []proto.AssistantEntryPlace{qaPlace(proto.AssistantEntryPlaceSpace, "hq")}), CurrentPlace(SystemPersona, "hq", "", "qa-main"), true, false},
		{"main session exclusion", qaWhere("unstated", nil, []proto.AssistantEntryPlace{qaPlace(proto.AssistantEntryPlaceTask, "qa-main")}), CurrentPlace(SystemPersona, "hq", "", "qa-main"), true, false},
		{"system exclusion covers main", qaWhere("unstated", nil, []proto.AssistantEntryPlace{systemCurrent}), CurrentPlace(SystemPersona, "", "", "qa-main"), true, false},
		{"external system exclusion irrelevant here", qaWhere("unstated", nil, []proto.AssistantEntryPlace{systemOld}), CurrentPlace(SystemPersona, "", "", "qa-main"), true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Allows(tc.where, nil, nil, tc.place, tc.main, "leader", qaNow, nil)
			if got != tc.want {
				t.Fatalf("Allows = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWhoAllowsRoles(t *testing.T) {
	cases := []struct {
		who  *proto.AssistantEntryWho
		role string
		want bool
	}{
		{qaWho("limited", "leader"), "leader", true},
		{qaWho("limited", "leader"), "worker", false},
		{qaWho("limited", "main", "leader"), "main", true},
		{qaWho("limited", "main"), "", true},
		{qaWho("limited", "main"), "qa-unknown-role", true},
		{qaWho("limited"), "worker", true},
		{qaWho("any", "main"), "worker", true},
		{qaWho("unstated", "main"), "worker", true},
		{nil, "worker", true},
	}
	for i, tc := range cases {
		if got := Allows(nil, tc.who, nil, CurrentPlace(SystemPersona, "", "", ""), false, tc.role, qaNow, nil); got != tc.want {
			t.Errorf("case %d: Allows = %v, want %v", i, got, tc.want)
		}
	}
}

func TestWhenAllowsDatePrecisionsAndTodoEvent(t *testing.T) {
	dateEnd := func(date string) *proto.AssistantEntryWhenEnd {
		return &proto.AssistantEntryWhenEnd{Date: date}
	}
	cases := []struct {
		name   string
		when   *proto.AssistantEntryWhen
		now    time.Time
		closed func(string) bool
		want   bool
	}{
		{"year start reached", qaWhen("limited", "2026", nil), qaNow, nil, true},
		{"year start future", qaWhen("limited", "2027", nil), qaNow, nil, false},
		{"month start reached", qaWhen("limited", "2026-12", nil), qaNow, nil, true},
		{"month start future", qaWhen("limited", "2027-01", nil), qaNow, nil, false},
		{"day start reached", qaWhen("limited", "2026-12-07", nil), qaNow, nil, true},
		{"day start future", qaWhen("limited", "2026-12-08", nil), qaNow, nil, false},
		{"year end includes the year", qaWhen("limited", "", dateEnd("2026")), qaNow, nil, true},
		{"year end elapsed", qaWhen("limited", "", dateEnd("2025")), qaNow, nil, false},
		{"month end includes the month", qaWhen("limited", "", dateEnd("2026-12")), qaNow, nil, true},
		{"month end elapsed", qaWhen("limited", "", dateEnd("2026-11")), qaNow, nil, false},
		{"day end includes that day", qaWhen("limited", "", dateEnd("2026-12-07")), qaNow, nil, true},
		{"day end elapsed", qaWhen("limited", "", dateEnd("2026-12-06")), qaNow, nil, false},
		{"closed todo hides", qaWhen("limited", "", &proto.AssistantEntryWhenEnd{Event: "todo_closed", Ref: "qa-todo"}), qaNow, func(ref string) bool { return ref == "qa-todo" }, false},
		{"open todo stays", qaWhen("limited", "", &proto.AssistantEntryWhenEnd{Event: "todo_closed", Ref: "qa-todo"}), qaNow, func(string) bool { return false }, true},
		{"unresolved todo stays", qaWhen("limited", "", &proto.AssistantEntryWhenEnd{Event: "todo_closed", Ref: "qa-todo"}), qaNow, nil, true},
		{"any mode still honors an explicit end", qaWhen("any", "", dateEnd("2026-12-06")), qaNow, nil, false},
		{"malformed start fails open", qaWhen("limited", "2026-1", nil), qaNow, nil, true},
		{"zero now fails open", qaWhen("limited", "2027", dateEnd("2025")), time.Time{}, nil, true},
		{"nil block", nil, qaNow, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Allows(nil, nil, tc.when, CurrentPlace(SystemPersona, "", "", ""), false, "worker", tc.now, tc.closed); got != tc.want {
				t.Fatalf("Allows = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWhereReincludedLiftsExclusionButNotPositivePlaces(t *testing.T) {
	projectP := qaPlace(proto.AssistantEntryPlaceProject, "qa-project-p")
	spaceS := qaPlace(proto.AssistantEntryPlaceSpace, "qa-space-s")
	taskT := qaPlace(proto.AssistantEntryPlaceTask, "qa-task-t")
	at := func(space, task string) [4]string {
		return CurrentPlace(SystemPersona, space, "qa-project-p", task)
	}
	unstated := func(reincluded ...proto.AssistantEntryPlace) *proto.AssistantEntryWhere {
		return &proto.AssistantEntryWhere{Mode: proto.AssistantEntryApplicabilityUnstated,
			Excluded: []proto.AssistantEntryPlace{projectP}, Reincluded: reincluded}
	}
	if got := Allows(unstated(taskT), nil, nil, at("qa-space-s", "qa-task-t"), false, "leader", qaNow, nil); !got {
		t.Fatal("reincluded task T did not lift project P's exclusion")
	}
	if got := Allows(unstated(taskT), nil, nil, at("qa-space-s", "qa-task-z"), false, "leader", qaNow, nil); got {
		t.Fatal("task Z was carried by an unrelated reincluded task T")
	}
	if got := Allows(unstated(), nil, nil, at("qa-space-s", "qa-task-t"), false, "leader", qaNow, nil); got {
		t.Fatal("empty reincluded changed the existing exclusion behavior")
	}

	limited := &proto.AssistantEntryWhere{Mode: proto.AssistantEntryApplicabilityLimited,
		Places: []proto.AssistantEntryPlace{spaceS}, Excluded: []proto.AssistantEntryPlace{projectP},
		Reincluded: []proto.AssistantEntryPlace{taskT}}
	if got := Allows(limited, nil, nil, at("qa-space-s", "qa-task-t"), false, "leader", qaNow, nil); !got {
		t.Fatal("T in space S should match both reincluded and the positive space limit")
	}
	// T is reinstated, but its current space Q is outside the positive places=[S]:
	// lifting excluded must not bypass the limited places check.
	if got := Allows(limited, nil, nil, at("qa-space-q", "qa-task-t"), false, "leader", qaNow, nil); got {
		t.Fatal("reincluded bypassed the positive places set")
	}
	if got := Allows(limited, nil, nil, at("qa-space-s", "qa-task-z"), false, "leader", qaNow, nil); got {
		t.Fatal("Z was not stopped by the still-active project exclusion")
	}
}

func TestPlaceCoordCollapsesInternalWhitespace(t *testing.T) {
	if got := placeCoord(" QA  Project\tA "); got != "qa project a" {
		t.Fatalf("placeCoord = %q", got)
	}
	w := qaWhere(proto.AssistantEntryApplicabilityLimited,
		[]proto.AssistantEntryPlace{{Kind: proto.AssistantEntryPlaceProject, ID: "QA  Project\tA"}}, nil)
	place := CurrentPlace(SystemPersona, "", "qa project a", "")
	if !Allows(w, nil, nil, place, false, "leader", qaNow, nil) {
		t.Fatal("whitespace-normalized place ids did not match")
	}
}

func TestTodoIDCurrentPlaceNormalizes(t *testing.T) {
	todo := CurrentPlace(SystemPersona, "", "", " TODO_AbC\t123 ")
	ref := qaPlace(proto.AssistantEntryPlaceTask, "todo_abc 123")
	if depth := placeCoverDepth(ref, todo, false); depth != PlaceTask {
		t.Fatalf("normalized TodoID cover depth = %d, want %d", depth, PlaceTask)
	}
}

func TestWhereReincludedNearestDepthWins(t *testing.T) {
	spaceX := qaPlace(proto.AssistantEntryPlaceSpace, "qa-space-x")
	projectY := qaPlace(proto.AssistantEntryPlaceProject, "qa-project-y")
	taskZ := qaPlace(proto.AssistantEntryPlaceTask, "qa-task-z")
	w := &proto.AssistantEntryWhere{Mode: proto.AssistantEntryApplicabilityUnstated,
		Excluded:   []proto.AssistantEntryPlace{spaceX, taskZ},
		Reincluded: []proto.AssistantEntryPlace{projectY}}
	at := func(project, task string) [4]string {
		return CurrentPlace(SystemPersona, "qa-space-x", project, task)
	}
	if got := Allows(w, nil, nil, at("qa-project-y", "qa-task-z"), false, "leader", qaNow, nil); got {
		t.Fatal("Z's deeper exclusion must win over Y's shallower reinclude")
	}
	if got := Allows(w, nil, nil, at("qa-project-y", ""), false, "leader", qaNow, nil); !got {
		t.Fatal("Y outside Z should be reinstated over X's shallower exclusion")
	}
	if got := Allows(w, nil, nil, at("", ""), false, "leader", qaNow, nil); got {
		t.Fatal("X outside Y must remain excluded")
	}

	same := &proto.AssistantEntryWhere{Mode: proto.AssistantEntryApplicabilityUnstated,
		Excluded:   []proto.AssistantEntryPlace{projectY},
		Reincluded: []proto.AssistantEntryPlace{projectY}}
	if got := Allows(same, nil, nil, at("qa-project-y", ""), false, "leader", qaNow, nil); got {
		t.Fatal("equal-depth excluded and reincluded must resolve to excluded")
	}
}
