package kb

import (
	"testing"
	"time"
)

func TestEvolveProjectGuardsCasualAndSinglePRNoise(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	now := time.Now().UTC()

	// Seed one real top-level repository project.
	if err := st.PutProject(&Project{Slug: "persona", Name: "Persona", Kind: "long", Status: "active", Created: now}); err != nil {
		t.Fatal(err)
	}

	// 1. Casual chat (P3 or casual tag) never auto-creates a standalone project.
	casualByTag := &Chat{ID: "chat-banter", Name: "Weekend Lounge", Tagging: Tagging{Importance: "P2", Tags: []string{"#闲聊"}}}
	if slug := e.evolveProject("Coffee Debate", "short", nil, "", casualByTag, true, "Talked about espresso", now); slug != "" {
		t.Fatalf("casual-tagged chat created project %q, want empty", slug)
	}
	casualByP3 := &Chat{ID: "chat-p3", Name: "Notices", Tagging: Tagging{Importance: "P3"}}
	if slug := e.evolveProject("Random Notice", "short", nil, "", casualByP3, true, "Minor notice", now); slug != "" {
		t.Fatalf("P3 chat created project %q, want empty", slug)
	}

	// An already-existing project still receives matched updates even from a casual chat.
	if slug := e.evolveProject("Persona", "long", nil, "", casualByTag, true, "Mentioned Persona launch", now); slug != "persona" {
		t.Fatalf("existing project in casual chat = %q, want persona", slug)
	}

	// 2. Single-PR / single-Issue / conventional-commit fragments never spawn standalone top-level projects.
	workChat := &Chat{ID: "chat-eng", Name: "Eng Sync", Tagging: Tagging{Importance: "P1", Tags: []string{"engineering"}}}
	for _, noisy := range []string{
		"PR #21812",
		"Issue #999",
		"#4210",
		"fix(web): button alignment",
		"feat(ios): dark mode tweak",
		"other-org/unknown-repo#77",
	} {
		if slug := e.evolveProject(noisy, "short", nil, "", workChat, true, "Discussed change", now); slug != "" {
			t.Fatalf("single-PR/Issue fragment %q created project %q, want empty", noisy, slug)
		}
	}

	// 3. Repo-scoped PR reference folds into the existing parent repository project instead of creating a new one.
	if slug := e.evolveProject("nwverse/persona#21812", "short", nil, "", workChat, true, "Merged KB guard PR", now); slug != "persona" {
		t.Fatalf("repo PR ref = %q, want folded into persona", slug)
	}

	// 4. Genuine new work in a non-casual chat still creates a project when ProjectsExistingOnly is off.
	if slug := e.evolveProject("Q4 Launch", "short", nil, "", workChat, true, "Kicked off launch plan", now); slug != "q4-launch" {
		t.Fatalf("legitimate project = %q, want q4-launch", slug)
	}
	if len(st.Projects()) != 2 {
		t.Fatalf("projects count = %d, want 2 (persona + q4-launch)", len(st.Projects()))
	}
}

func TestEvolveProjectExistingOnlyTopDownGovernance(t *testing.T) {
	e := testEngine(t, nil)
	e.ProjectsExistingOnly = func() bool { return true }
	st := e.Store
	now := time.Now().UTC()

	if err := st.PutProject(&Project{Slug: "core-platform", Name: "Core Platform", Kind: "long", Status: "active", Created: now}); err != nil {
		t.Fatal(err)
	}
	workChat := &Chat{ID: "chat-work", Name: "Work", Tagging: Tagging{Importance: "P1"}}

	// Existing project is classified and updated normally.
	if slug := e.evolveProject("Core Platform", "long", nil, "", workChat, true, "Updated roadmap", now); slug != "core-platform" {
		t.Fatalf("existing project = %q, want core-platform", slug)
	}
	// Unmatched project is NOT auto-created under ProjectsExistingOnly.
	if slug := e.evolveProject("Brand New Initiative", "short", nil, "", workChat, true, "Mentioned once", now); slug != "" {
		t.Fatalf("existing-only mode auto-created %q, want empty", slug)
	}
	// Explicit user creation via Apply still works in top-down mode.
	created, err := e.Apply(KindProject, "Mobile Redesign", Update{Name: "Mobile Redesign", Kind: "long"})
	if err != nil || created != "mobile-redesign" {
		t.Fatalf("explicit Apply = (%q, %v), want (mobile-redesign, nil)", created, err)
	}
}
