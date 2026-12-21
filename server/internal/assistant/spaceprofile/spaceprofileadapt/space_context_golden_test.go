package spaceprofileadapt

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/prompts"
)

// TestGoldenSpaceContext moved out of the assistant root with the profile glue. The existing golden fixtures stay
// in assistant/testdata/prompts so a targeted, non-update rerun verifies the same bytes.
func TestGoldenSpaceContext(t *testing.T) {
	now := time.Date(2026, 11, 22, 21, 30, 0, 0, time.UTC)
	for _, tc := range []struct{ name, language string }{{"zh-Hans", ""}, {"en", "English"}, {"ja", "日本語"}} {
		c := prompts.SpaceContext{Now: now, Zone: "UTC", Owner: "Example user", Title: "qa-plain", Language: tc.language}
		goldenSpaceContext(t, "space_context."+tc.name, prompts.RenderSpaceContext(c))
		c.Title, c.Role = "example-space", prompts.SpaceRoleSupervisor
		goldenSpaceContext(t, "space_context.supervisor."+tc.name, prompts.RenderSpaceContext(c))
		c.Role = prompts.SpaceRoleMember
		goldenSpaceContext(t, "space_context.unassigned."+tc.name, prompts.RenderSpaceContext(c))
		c.SpaceSupervisorID, c.SpaceSupervisorTitle = "example-lead", "Example supervisor"
		goldenSpaceContext(t, "space_context.member."+tc.name, prompts.RenderSpaceContext(c))
	}
	goldenSpaceContext(t, "space_context.health", prompts.RenderSpaceContext(prompts.SpaceContext{Now: now, Zone: "UTC", Health: true}))
}

func goldenSpaceContext(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("..", "..", "testdata", "prompts", name+".golden")
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if got == "" {
			t.Fatalf("%s: refusing to write an empty golden", name)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if got != string(want) {
		t.Errorf("%s differs from %s\n--- got ---\n%s\n--- want ---\n%s", name, path, got, want)
	}
}
