package uiplacements_test

import (
	"encoding/json"
	"os"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/uiplacements"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func TestProjectAcceptsCanonicalScopeIDs(t *testing.T) {
	raw, err := os.ReadFile("../../../../spec/fixtures/ui-placements/scope-ids.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Input string
			Valid bool
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	owner := domaintest.Ok(t, uiplacements.ParseOwner("hub_public", "example-hub", "layout-manager"))
	revision := domaintest.Ok(t, uiplacements.ParseRevision("layout-a"))
	digest := domaintest.Ok(t, uiplacements.ParseDigest("current-recommendation"))
	var empty uiplacements.Sheet
	layout := uiplacements.NewLayout(owner, revision, empty, empty)
	var choices uiplacements.Choices
	recommendation := uiplacements.NewRecommendation(digest, empty, choices)
	for _, sample := range fixture.Cases {
		t.Run(strconv.Quote(sample.Input), func(t *testing.T) {
			_, failure := outcome.Unpack(uiplacements.Project(layout, recommendation, uiplacements.ParseScope(sample.Input)))
			if accepted := failure == nil; accepted != sample.Valid {
				t.Errorf("scope accepted = %t, want %t", accepted, sample.Valid)
			}
		})
	}
}
