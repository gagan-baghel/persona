package agentlistviewadapt_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/agentlistview/agentlistviewadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestEveryWordRoundTripsAndOthersAreRefused(t *testing.T) {
	for _, word := range []assistantwire.AgentsGrouping{"repo", "space", "todo", "state", "machine", "app", "recent", "direction"} {
		if got, err := agentlistviewadapt.Grouping(word); err != nil || got != word {
			t.Errorf("Grouping(%q) = %q, %v", word, got, err)
		}
	}
	for word, activity := range map[assistantwire.AgentsSort]bool{"priority": false, "updated": true, "structural": false} {
		got, err := agentlistviewadapt.Order(word)
		if err != nil || got != (assistantwire.AgentsOrder{Sort: word, SortByActivity: activity}) {
			t.Errorf("Order(%q) = %+v, %v", word, got, err)
		}
	}
	for _, word := range []assistantwire.AgentsGrouping{"", "Machine", "project", "priority"} {
		if got, err := agentlistviewadapt.Grouping(word); err == nil || got != "" {
			t.Errorf("Grouping(%q) = %q, %v, want a refusal", word, got, err)
		}
	}
	for _, word := range []assistantwire.AgentsSort{"", "state", "activity", "machine"} {
		if got, err := agentlistviewadapt.Order(word); err == nil || got != (assistantwire.AgentsOrder{}) {
			t.Errorf("Order(%q) = %+v, %v, want a refusal", word, got, err)
		}
	}
}

func TestTheActivitySwitchStandsForASort(t *testing.T) {
	if got := agentlistviewadapt.OrderOfActivity(true); got != (assistantwire.AgentsOrder{Sort: "updated", SortByActivity: true}) {
		t.Errorf("on = %+v", got)
	}
	// off is the default order, not structural (#21940)
	if got := agentlistviewadapt.OrderOfActivity(false); got != (assistantwire.AgentsOrder{Sort: "priority"}) {
		t.Errorf("off = %+v", got)
	}
}

func TestEveryRowStyleRoundTripsAndOthersAreRefused(t *testing.T) {
	for _, word := range []assistantwire.AgentsRowStyle{"avatar", "compact", "cards", "list"} {
		if got, err := agentlistviewadapt.RowStyle(word); err != nil || got != word {
			t.Errorf("RowStyle(%q) = %q, %v", word, got, err)
		}
	}
	for _, word := range []assistantwire.AgentsRowStyle{"", "List", "thin", "priority"} {
		if got, err := agentlistviewadapt.RowStyle(word); err == nil || got != "" {
			t.Errorf("RowStyle(%q) = %q, %v, want a refusal", word, got, err)
		}
	}
}
