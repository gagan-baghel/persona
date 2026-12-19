package navprefs_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/navprefs"
)

func TestPlacementFixtureLegacyNavigationWrite(t *testing.T) {
	data, err := os.ReadFile("../../../../spec/fixtures/ui-placements/activation.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Input struct {
				RetiredNavigation navprefs.Record `json:"retired_navigation"`
				LegacyWrite       navprefs.Record `json:"legacy_write"`
			}
			Expected struct {
				LegacyNavigation navprefs.Record `json:"legacy_navigation"`
			}
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	c := fixture.Cases[0]
	if err := c.Input.LegacyWrite.Check(); err != nil {
		t.Fatal(err)
	}
	navigation := c.Input.RetiredNavigation
	changed := navigation.Apply(c.Input.LegacyWrite)
	if want := c.Expected.LegacyNavigation; !reflect.DeepEqual(navigation, want) {
		t.Fatalf("navigation after reconnect = %+v, want %+v", navigation, want)
	}
	if changed.Pages == nil || changed.Overview == nil || changed.Start != nil || changed.Tabs != nil {
		t.Fatalf("reconnect must only write pages and overview: %+v", changed)
	}
	if navigation.Tabs == nil || len(*navigation.Tabs) != 0 {
		t.Fatal("reconnect lost the explicit empty phone pins")
	}
}

func TestPlacementBehaviorSidebar(t *testing.T) {
	data, err := os.ReadFile("../../../../spec/fixtures/ui-placements/behavior.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Sidebar struct {
			Initial, Legacy, Expected navprefs.Record
			Protected                 string
		}
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	sample := fixture.Sidebar
	var record navprefs.Record
	for _, write := range []navprefs.Record{sample.Initial, sample.Legacy} {
		if err := write.Check(); err != nil {
			t.Fatal(err)
		}
		changed := record.Apply(write)
		if !reflect.DeepEqual(changed.SidebarOmitted, write.SidebarOmitted) {
			t.Fatalf("write changed unrelated mask: %+v", changed)
		}
	}
	if !reflect.DeepEqual(record, sample.Expected) {
		t.Fatalf("after legacy reorder = %+v, want %+v", record, sample.Expected)
	}
	if _, err := navprefs.EditSidebarOmitted(record.SidebarOmitted, "omit_page", sample.Protected); err == nil {
		t.Fatalf("allowed omission of %s", sample.Protected)
	}
	if got := navprefs.ProjectSidebarOmitted(append(record.SidebarOmitted, sample.Protected)); !reflect.DeepEqual(got, sample.Expected.SidebarOmitted) {
		t.Fatalf("projected protected page: %v", got)
	}
}
