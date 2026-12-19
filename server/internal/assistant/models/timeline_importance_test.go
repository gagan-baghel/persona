package models

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestTimelineImportancePurposeRegistration(t *testing.T) {
	var found *ModelPurpose
	for i := range ModelPurposes {
		if ModelPurposes[i].ID == PurposeTimelineImportance {
			found = &ModelPurposes[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("purpose %q not registered in modelPurposes", PurposeTimelineImportance)
	}
	if found.Parent != "inbox.triage" || found.Kind != "api" || found.Group != "group_triage" {
		t.Fatalf("unexpected purpose definition: %+v", *found)
	}
	if OwnModelRecord(PurposeTimelineImportance) {
		t.Fatalf("purpose %q must stay read-only (not in ownModelRecord)", PurposeTimelineImportance)
	}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		loc := found.Localized(lang)
		if loc.Name == "" || strings.Contains(loc.Name, "name_timeline_importance") {
			t.Fatalf("missing localized name for %s: %q", lang, loc.Name)
		}
		if loc.Description == "" || strings.Contains(loc.Description, "desc_timeline_importance") {
			t.Fatalf("missing localized description for %s: %q", lang, loc.Description)
		}
	}
}
