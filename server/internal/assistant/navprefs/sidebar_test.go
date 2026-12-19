package navprefs_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/navprefs"
)

func TestSidebarOmittedRecord(t *testing.T) {
	for _, wire := range []string{`{}`, `{"sidebar_omitted":[]}`, `{"sidebar_omitted":["inbox"]}`} {
		var record navprefs.Record
		if err := json.Unmarshal([]byte(wire), &record); err != nil {
			t.Fatal(err)
		}
		if got, err := json.Marshal(record); err != nil || string(got) != wire {
			t.Fatalf("round trip %s: %s, %v", wire, got, err)
		}
	}
	for _, invalid := range [][]string{{"settings"}, {""}, {"p:bad"}, slices.Repeat([]string{"home"}, navprefs.PagesMost+1)} {
		if err := (navprefs.Record{Pages: &navprefs.Pages{}, SidebarOmitted: invalid}).Check(); err == nil {
			t.Errorf("accepted invalid mask: %v", invalid)
		}
	}
	pages := &navprefs.Pages{Shown: []string{"inbox"}, Hidden: []string{"tasks"}}
	record := navprefs.Record{Pages: pages}
	changed := record.Apply(navprefs.Record{SidebarOmitted: []string{"knowledge", "kb", "schedules", "todos", "tasks", "personal-todos"}})
	want := []string{"kb", "routines", "todos", "tasks", "personal-todos"}
	if !slices.Equal(changed.SidebarOmitted, want) || !slices.Equal(record.SidebarOmitted, want) || changed.Pages != nil || record.Pages != pages {
		t.Fatalf("mask changed the arrangement: %+v, %+v", record, changed)
	}
	if got := navprefs.ProjectSidebarOmitted([]string{"settings"}); !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("projected protected settings: %#v", got)
	}
}
