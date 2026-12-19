package node

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func inspectNodeSkill(t *testing.T, n *Node, in assistantwire.SkillInspectRequest) assistantwire.SkillInspection {
	t.Helper()
	raw, err := n.handle(t.Context(), assistantwire.DeviceSkillInspect, mustJSON(in))
	if err != nil {
		t.Fatal(err)
	}
	return raw.(assistantwire.SkillInspection)
}

func TestInspectSharedSkillSources(t *testing.T) {
	n, _ := testNode(t)
	user, plugins := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_SKILLS_DIR", user)
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	const skillText = "---\ndescription: Example notes\n---\nRead the example.\n"
	writeFile(t, filepath.Join(user, "imported", "SKILL.md"), skillText)
	writeFile(t, filepath.Join(plugins, "contributed", "SKILL.md"), skillText)
	for _, tc := range []struct {
		name, file string
		source     assistantwire.SkillInspectSource
	}{
		{"persona-views", "references/charts-and-diagrams.md", assistantwire.SkillInspectBuiltin},
		{"imported", "SKILL.md", assistantwire.SkillInspectUser},
		{"contributed", "SKILL.md", assistantwire.SkillInspectExtension},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := inspectNodeSkill(t, n, assistantwire.SkillInspectRequest{
				Scope: assistantwire.SkillInspectShared, Cwd: n.home, Name: tc.name, File: tc.file,
			})
			if out.Status != assistantwire.SkillInspectReady || out.Source != tc.source || out.ActiveFile != tc.file ||
				out.Content == "" || out.ContentBytes != int64(len(out.Content)) || out.Truncated || len(out.Files) == 0 ||
				out.Files[0].Path != "SKILL.md" || out.TotalBytes < out.ContentBytes {
				t.Fatalf("inspection = %+v", out)
			}
			if tc.source != assistantwire.SkillInspectBuiltin && out.Content != skillText {
				t.Fatalf("unexpected shared skill text: %q", out.Content)
			}
		})
	}
	writeFile(t, filepath.Join(user, "persona-views", "SKILL.md"), skillText)
	for _, name := range []string{"persona-views", "persona-machine-ops"} {
		out := inspectNodeSkill(t, n, assistantwire.SkillInspectRequest{
			Scope: assistantwire.SkillInspectShared, Cwd: n.home, Name: name, File: "SKILL.md",
		})
		if name == "persona-views" && (out.Source != assistantwire.SkillInspectUser || out.Content != skillText) ||
			name == "persona-machine-ops" && out.Status != assistantwire.SkillInspectNotFound {
			t.Fatalf("shared precedence or provisioning was ignored: %+v", out)
		}
	}
}

func TestInspectCLISkillConfinesAndBoundsFiles(t *testing.T) {
	fakeClaudeManagedSettings(t)
	n := cliTest(t).n
	cwd, profile := t.TempDir(), t.TempDir()
	skill := filepath.Join(profile, "skills", "packaged")
	const skillText = "---\nname: review\ndescription: Inspect a change\n---\nReview the change.\n"
	const note = "Notes for the review.\n"
	writeFile(t, filepath.Join(skill, "SKILL.md"), skillText)
	writeFile(t, filepath.Join(skill, "references", "nested", "notes.md"), note)
	writeFile(t, filepath.Join(skill, "references", "data.bin"), "readable\x00binary")
	writeFile(t, filepath.Join(skill, "references", "invalid.txt"), "broken\xff")
	writeFile(t, filepath.Join(skill, "references", ".hidden", "detail.md"), "hidden details")
	writeFile(t, filepath.Join(skill, "scripts", "manual.txt"), "outside the inspection surface")
	largePrefix := strings.Repeat("a", skillInspectFileLimit-1)
	large := largePrefix + "\u65e5\n"
	writeFile(t, filepath.Join(skill, "references", "large.md"), large)

	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "private.md"), "outside file")
	symlink(t, filepath.Join(outside, "private.md"), filepath.Join(skill, "references", "escape.md"))
	symlink(t, outside, filepath.Join(skill, "references", "external"))
	symlink(t, filepath.Join("nested", "notes.md"), filepath.Join(skill, "references", "alias.md"))

	in := assistantwire.SkillInspectRequest{Scope: assistantwire.SkillInspectCLI, Cwd: cwd, ConfigDir: profile,
		Name: "review", File: "references/large.md", Launcher: "claude", Owner: "manager", Machine: "computer"}
	out := inspectNodeSkill(t, n, in)
	wantFiles := []assistantwire.SkillInspectFile{
		{Path: "SKILL.md", SizeBytes: int64(len(skillText))},
		{Path: "references/alias.md", SizeBytes: int64(len(note))},
		{Path: "references/large.md", SizeBytes: int64(len(large))},
		{Path: "references/nested/notes.md", SizeBytes: int64(len(note))},
	}
	if out.Status != assistantwire.SkillInspectReady || out.Source != assistantwire.SkillInspectLocalCLI || out.ActiveFile != in.File ||
		!slices.Equal(out.Files, wantFiles) || out.TotalBytes != int64(len(skillText)+len(large)+2*len(note)) ||
		!out.Truncated || out.ContentBytes != int64(len(large)) || !utf8.ValidString(out.Content) || out.Content != largePrefix {
		t.Fatalf("large file: status %s, source %s, files %+v, sizes %d/%d, active %q, truncated %v, content length %d",
			out.Status, out.Source, out.Files, out.TotalBytes, out.ContentBytes, out.ActiveFile, out.Truncated, len(out.Content))
	}
	for _, invalid := range []string{"references/escape.md", "references/external/private.md", "references/data.bin", "references/.hidden/detail.md", "references/../SKILL.md", "/SKILL.md", "references/x\x00.md"} {
		in.File = invalid
		out := inspectNodeSkill(t, n, in)
		if out.Status != assistantwire.SkillInspectNotFound || out.Content != "" || out.ActiveFile != "" {
			t.Errorf("opening %q returned %+v", in.File, out)
		}
	}
	in.File = "references/alias.md"
	if out := inspectNodeSkill(t, n, in); out.Status != assistantwire.SkillInspectReady || out.Content != note {
		t.Fatalf("in-root alias returned %+v", out)
	}
	in.File = "SKILL.md"
	writeFile(t, filepath.Join(profile, "settings.json"), `{"skillOverrides":{"review":"off"}}`)
	if out := inspectNodeSkill(t, n, in); out.Status != assistantwire.SkillInspectNotFound || out.Content != "" {
		t.Fatalf("disabled CLI skill remained visible: %+v", out)
	}
	outsideSkill := filepath.Join(outside, "SKILL.md")
	writeFile(t, outsideSkill, "---\nname: redirected\n---\nOutside instructions.\n")
	redirected := filepath.Join(profile, "skills", "redirected", "SKILL.md")
	writeFile(t, filepath.Join(filepath.Dir(redirected), "placeholder"), "")
	symlink(t, outsideSkill, redirected)
	in.Name = "redirected"
	if out := inspectNodeSkill(t, n, in); out.Status != assistantwire.SkillInspectNotFound || len(out.Files) != 0 || out.Content != "" {
		t.Fatalf("outside SKILL.md redefined the skill root: %+v", out)
	}
}

func TestInspectSharedSkillFileCountLimit(t *testing.T) {
	n, _ := testNode(t)
	user := t.TempDir()
	t.Setenv("PERSONA_SKILLS_DIR", user)
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	writeFile(t, filepath.Join(user, "example", "SKILL.md"), "Notes.")
	for i := range 101 {
		writeFile(t, filepath.Join(user, "example", "references", fmt.Sprintf("note-%03d.md", i)), "x")
	}
	out := inspectNodeSkill(t, n, assistantwire.SkillInspectRequest{
		Scope: assistantwire.SkillInspectShared, Cwd: n.home, Name: "example", File: "references/note-100.md",
	})
	if out.Status != assistantwire.SkillInspectNotFound || out.Content != "" || len(out.Files) != 100 || out.TotalBytes != 105 ||
		out.Files[len(out.Files)-1].Path != "references/note-098.md" {
		t.Fatalf("oversized manifest: %+v", out)
	}
}

func TestInspectAgySkillDoesNotProvisionFiles(t *testing.T) {
	n, _ := runtimeNode(t)
	_ = dialRuntime(t, n, agyAssistantHello())
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", t.TempDir())
	t.Setenv("PERSONA_SKILLS_DIR", t.TempDir())
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	cwd := filepath.Join(n.home, "prepared-assistant")
	n.mu.Lock()
	n.assistantPrepared = map[string]assistantPrepareState{assistantPrepareDir(cwd): {}}
	n.mu.Unlock()
	const body = "---\nname: example\n---\nInstructions.\n"
	root := filepath.Join(cwd, ".agents", "skills")
	writeFile(t, filepath.Join(root, "example", "SKILL.md"), body)
	out := inspectNodeSkill(t, n, assistantwire.SkillInspectRequest{Scope: assistantwire.SkillInspectCLI, Name: "example",
		File: "SKILL.md", Cwd: cwd, Owner: "manager", Machine: "computer", Launcher: agyAgent})
	if out.Status != assistantwire.SkillInspectReady || out.Content != body {
		t.Fatalf("agy inspection = %+v", out)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "example" {
		t.Fatalf("inspection changed the prepared skill directory: %v, %v", entries, err)
	}
}

func TestCLISkillCatalogDoesNotExposeSkillDirectory(t *testing.T) {
	fakeClaudeManagedSettings(t)
	n := cliTest(t).n
	profile := t.TempDir()
	writeFile(t, filepath.Join(profile, "skills", "example", "SKILL.md"), "---\nname: example\n---\nNotes.\n")
	catalog, err := n.skillCatalog(t.Context(), skillCatalogRequest{Owner: "manager", Launcher: "claude", Cwd: t.TempDir(), ConfigDir: profile})
	if err != nil || len(catalog.Skills) != 1 {
		t.Fatalf("skill discovery = %+v, %v", catalog, err)
	}
	raw, err := json.Marshal(catalog)
	if err != nil || strings.Contains(string(raw), "SKILL.md") || strings.Contains(string(raw), profile) {
		t.Fatalf("skill catalog exposed its path: %s, %v", raw, err)
	}
}
