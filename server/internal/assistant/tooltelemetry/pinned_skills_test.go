package tooltelemetry

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestPinnedSharedSkillsResolvePerDirectory(t *testing.T) {
	store := testDatabase(t)
	c := New("owner", func() Database { return store }, t.Logf)
	if out := c.PinnedSkills(t.Context(), false, "en"); len(out.Names) != 0 || out.Language != "" {
		t.Fatal("an untouched Manager sent a skill selection")
	}
	_, err := c.savePins(t.Context(), false, []assistantwire.CapabilityPin{
		{Kind: assistantwire.CapabilitySkill, Name: "shared", Scene: "*", Mode: assistantwire.CapabilityPinned},
		{Kind: assistantwire.CapabilitySkill, Name: "shared", Scene: "space", Mode: assistantwire.CapabilityFolded},
		{Kind: assistantwire.CapabilitySkill, Name: "space-skill", Scene: "space", Mode: assistantwire.CapabilityPinned},
		{Kind: assistantwire.CapabilityTool, Name: "ask_user", Scene: "*", Mode: assistantwire.CapabilityPinned},
	})
	if err != nil {
		t.Fatal(err)
	}
	common, space := c.PinnedSkills(t.Context(), false, "en"), c.PinnedSkills(t.Context(), true, "ja")
	if !slices.Equal(common.Names, []string{"shared"}) || !slices.Equal(space.Names, []string{"space-skill"}) || space.Language != "ja" {
		t.Fatalf("incorrect effective pins: common %+v, space %+v", common, space)
	}
}
