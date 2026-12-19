package assistantskills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

func skill(t *testing.T, dir, name, desc string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, name, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	md := "---\nname: " + name + "\ndescription: " + desc + "\n---\n\n# " + name + "\n"
	if err := os.WriteFile(filepath.Join(dir, name, "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
}

func quiet(string, ...any) {}

// The user's skills are linked in, follow their space, and a skill gone from it is unlinked; a directory the user put
// in the assistant's skills themselves is never touched.
func TestSyncLinksTheUsersSkills(t *testing.T) {
	user, dir := t.TempDir(), filepath.Join(t.TempDir(), ".claude", "skills")
	skill(t, user, "alpha", "first")
	skill(t, user, "beta", "second")
	if err := os.MkdirAll(filepath.Join(dir, "beta"), 0o755); err != nil { // the user's own, in place
		t.Fatal(err)
	}
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dir, "alpha")); err != nil || target != filepath.Join(user, "alpha") {
		t.Fatalf("alpha: %q %v", target, err)
	}
	if !hasSkill(dir, "alpha") {
		t.Fatal("alpha is not usable through the link")
	}
	if st, err := os.Lstat(filepath.Join(dir, "beta")); err != nil || st.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("beta, a directory of the user's own, was replaced: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(user, "alpha")); err != nil {
		t.Fatal(err)
	}
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("a link to a skill gone from the user's space stayed: %v", err)
	}
}

// What an older personad copied in (a skill, with its stamp) moves to the user's space once and is linked back.
func TestSyncMovesTheOldCopy(t *testing.T) {
	user, dir := filepath.Join(t.TempDir(), "skills"), t.TempDir()
	skill(t, dir, "lark-gateway", "Feishu through a Lark gateway")
	if err := os.WriteFile(filepath.Join(dir, "lark-gateway", "scripts", "ol.sh"), []byte("#!/bin/bash\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, legacyStamp), []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var said []string
	if err := Sync(dir, user, Selection{}, func(f string, a ...any) { said = append(said, f) }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(user, "lark-gateway", "scripts", "ol.sh")); err != nil {
		t.Fatalf("not moved: %v", err)
	}
	if st, err := os.Lstat(filepath.Join(dir, "lark-gateway")); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("not linked back: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "lark-gateway", "scripts", "ol.sh")); err != nil {
		t.Fatalf("ol.sh is not reachable where the node looks: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, legacyStamp)); !os.IsNotExist(err) {
		t.Fatal("the old stamp stayed: the move would be tried again")
	}
	if len(said) == 0 {
		t.Fatal("the move is not logged")
	}
}

// The user already has the skill in their space: the old copy goes, theirs is linked.
func TestSyncOldCopyGivesWayToTheUsers(t *testing.T) {
	user, dir := t.TempDir(), t.TempDir()
	skill(t, user, "lark-gateway", "mine")
	skill(t, dir, "lark-gateway", "old copy")
	if err := os.WriteFile(filepath.Join(dir, legacyStamp), []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if target, _ := os.Readlink(filepath.Join(dir, "lark-gateway")); target != filepath.Join(user, "lark-gateway") {
		t.Fatalf("lark-gateway points at %q", target)
	}
}

// An extension's skill copied in next to the old stamp stays the extension's: only what the old personad left moves.
func TestSyncOldCopyLeavesExtensionSkills(t *testing.T) {
	user, dir := t.TempDir(), t.TempDir()
	skill(t, dir, "from-extension", "an extension's")
	if err := os.WriteFile(filepath.Join(dir, "from-extension", pluginStamp), []byte("ext abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, legacyStamp), []byte("abc\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	migrate(dir, user, quiet)
	if _, err := os.Stat(filepath.Join(user, "from-extension")); !os.IsNotExist(err) {
		t.Fatal("an extension's skill moved into the user's space")
	}
}

// Without the stamp nothing moves: a directory the user put there is theirs.
func TestNoStampNoMove(t *testing.T) {
	user, dir := t.TempDir(), t.TempDir()
	skill(t, dir, "lark-gateway", "placed by hand")
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(user, "lark-gateway")); !os.IsNotExist(err) {
		t.Fatal("moved a directory personad never put there")
	}
}

// A built-in skill is one Persona may redistribute: anything else goes in the user's space.
func TestBuiltinsAreRedistributable(t *testing.T) {
	for _, n := range embeddedBuiltinNames(true) {
		if Redistributable[n] == "" {
			t.Errorf("built-in skill %s is not registered as redistributable (embed.go)", n)
		}
	}
}

func TestSettingsSkillRouting(t *testing.T) {
	guide, err := fs.Sub(builtin, settingsSkillName)
	if err != nil {
		t.Fatal(err)
	}
	body, err := fs.ReadFile(guide, "SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")); n > 35 || len(body) > 1536 {
		t.Errorf("settings router has %d lines and %d bytes, want at most 35 lines and 1536 bytes", n, len(body))
	}
	header, err := readHeader(strings.NewReader(string(body)))
	if err != nil || HeaderValue(header, "name") != settingsSkillName || description(header) == "" {
		t.Fatalf("invalid settings skill frontmatter: %q (%v)", header, err)
	}
	var links []string
	for _, match := range regexp.MustCompile(`\]\(([^)]*)\)`).FindAllStringSubmatch(string(body), -1) {
		link := match[1]
		if !fs.ValidPath(link) {
			t.Errorf("invalid relative link %q", link)
			continue
		}
		if st, err := fs.Stat(guide, link); err != nil || !st.Mode().IsRegular() {
			t.Errorf("linked reference is not a file: %q (%v)", link, err)
		}
		links = append(links, link)
	}
	want := []string{
		"references/preferences.md", "references/intelligence.md", "references/capabilities.md", "references/system.md",
		"references/multi-assistant-and-device.md",
	}
	refs, err := fs.ReadDir(guide, "references")
	if err != nil || len(refs) != len(want) || !slices.Equal(links, want) {
		t.Fatalf("router links %v with %d references present (%v), want %v", links, len(refs), err, want)
	}
}

func TestSettingsSkillSyncFollowsSelection(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	cwd, user := t.TempDir(), t.TempDir()
	skill(t, user, "notes", "My notes")
	claude := filepath.Join(cwd, ".claude", "skills")
	codex := filepath.Join(cwd, ".agents", "skills")
	selection := Selection{WorkGuide: true}
	var legacyList string
	var legacyStamps []string
	for _, enabled := range []bool{false, true, false} {
		selection.SettingsSkill = enabled
		var stamps []string
		for _, dir := range []string{claude, codex} {
			if err := Sync(dir, user, selection, t.Logf); err != nil {
				t.Fatal(err)
			}
			stamps = append(stamps, readString(t, filepath.Join(dir, builtinStamp)))
			at := filepath.Join(dir, settingsSkillName)
			if !enabled {
				if _, err := os.Lstat(at); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("disabled guide remains at %s: %v", at, err)
				}
				continue
			}
			if err := fs.WalkDir(builtin, settingsSkillName, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				want, err := fs.ReadFile(builtin, path)
				if err != nil {
					return err
				}
				if got := readString(t, filepath.Join(dir, filepath.FromSlash(path))); got != string(want) {
					t.Errorf("the installed %s differs from its embedded file", path)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		listed := List(user, selection)
		if got := slices.ContainsFunc(listed, func(s Skill) bool { return s.Name == settingsSkillName && s.Source == "builtin" }); got != enabled {
			t.Fatalf("SettingsSkill=%t, List contains guide: %t", enabled, got)
		}
		entries, err := LocalCatalog([]Root{{Path: claude, Source: "project"}, {Path: codex, Source: "project"}})
		if err != nil {
			t.Fatal(err)
		}
		entries = slices.DeleteFunc(entries, func(e Entry) bool { return e.Name != settingsSkillName })
		if enabled && len(entries) != 1 || !enabled && len(entries) != 0 {
			t.Fatalf("SettingsSkill=%t, native catalog entries: %+v", enabled, entries)
		}
		if !enabled {
			encoded, err := json.Marshal(listed)
			if err != nil {
				t.Fatal(err)
			}
			if legacyStamps == nil {
				legacyList, legacyStamps = string(encoded), stamps
			} else if string(encoded) != legacyList || !slices.Equal(stamps, legacyStamps) {
				t.Fatal("disabling the settings guide changed the legacy skill list or installation stamps")
			}
		}
	}
}

func TestSettingsSkillYieldsToOverrides(t *testing.T) {
	for _, source := range []string{"user", "plugin"} {
		t.Run(source, func(t *testing.T) {
			cwd, user, plugins := t.TempDir(), t.TempDir(), t.TempDir()
			t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
			selection := Selection{SettingsSkill: true}
			var want string
			if source == "user" {
				skill(t, user, settingsSkillName, "My guide")
				want = readString(t, filepath.Join(user, settingsSkillName, "SKILL.md"))
			} else {
				want = "Extension guide"
				guide := PluginSkill{Name: settingsSkillName, Plugin: "example", Digest: "v1", Files: map[string][]byte{"SKILL.md": []byte(want)}}
				if need, err := ApplyPlugins(plugins, []PluginSkill{guide}); err != nil || len(need) != 0 {
					t.Fatal(need, err)
				}
			}
			for _, root := range []string{".claude", ".agents"} {
				dir := filepath.Join(cwd, root, "skills")
				if err := Sync(dir, user, selection, t.Logf); err != nil {
					t.Fatal(err)
				}
				if got := readString(t, filepath.Join(dir, settingsSkillName, "SKILL.md")); got != want {
					t.Fatalf("%s: expected %s guide, got %q", root, source, got)
				}
			}
			var sources []string
			for _, entry := range List(user, selection) {
				if entry.Name == settingsSkillName {
					sources = append(sources, entry.Source)
				}
			}
			if !slices.Equal(sources, []string{source}) || SettingsSkillReady(cwd) {
				t.Fatalf("expected only the %s guide, got %v, managed: %t", source, sources, SettingsSkillReady(cwd))
			}
		})
	}
}

func TestSettingsSkillLinkRequiresInstalledGuide(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	cwd, user := t.TempDir(), t.TempDir()
	claude := filepath.Join(cwd, ".claude", "skills")
	codex := filepath.Join(cwd, ".agents", "skills")
	selection := Selection{SettingsSkill: true}
	for _, dir := range []string{claude, codex} {
		if err := Sync(dir, user, selection, t.Logf); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(filepath.Join(claude, settingsSkillName, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	if err := Sync(codex, user, selection, t.Logf); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(codex, settingsSkillName)); !os.IsNotExist(err) || SettingsSkillReady(cwd) {
		t.Fatalf("missing managed file still considered installed: link error %v", err)
	}
}

func TestSettingsSkillSyncKeepsLocalReplacement(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	dir, user := t.TempDir(), t.TempDir()
	if err := Sync(dir, user, Selection{SettingsSkill: true}, t.Logf); err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(dir, settingsSkillName)
	if err := os.RemoveAll(at); err != nil {
		t.Fatal(err)
	}
	skill(t, dir, settingsSkillName, "My own settings guide")
	path := filepath.Join(at, "SKILL.md")
	want := readString(t, path)
	for _, enabled := range []bool{false, true} {
		if err := Sync(dir, user, Selection{SettingsSkill: enabled}, t.Logf); err != nil {
			t.Fatal(err)
		}
		if got := readString(t, path); got != want {
			t.Fatalf("SettingsSkill=%t replaced the local skill", enabled)
		}
	}
}

func TestListAndDescriptions(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir()) // not this machine's plugins' skills
	user := t.TempDir()
	skill(t, user, "alpha", `"quoted one"`)
	if err := os.MkdirAll(filepath.Join(user, "folded"), 0o755); err != nil {
		t.Fatal(err)
	}
	md := "---\nname: folded\ndescription: >\n  first line\n  second line\nlicense: MIT\n---\n"
	if err := os.WriteFile(filepath.Join(user, "folded", "SKILL.md"), []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(user, "no-skill-md"), 0o755); err != nil {
		t.Fatal(err)
	}
	got := List(user, Selection{})
	// The user's, then the built-in ones that need no connector (persona-office and persona-views).
	if len(got) != 4 || got[0] != (Skill{"alpha", "quoted one", "user"}) || got[1] != (Skill{"folded", "first line second line", "user"}) ||
		got[2].Name != "persona-office" || got[2].Source != "builtin" || !strings.HasPrefix(got[2].Description, "Create Word") ||
		got[3].Name != "persona-views" || got[3].Source != "builtin" || !strings.HasPrefix(got[3].Description, "Use before constructing persona-view") {
		t.Fatalf("%+v", got)
	}
}

// A built-in skill that needs a connector (Requires) is in while it is signed in on the hub and out once it is not. The
// user's own skill of the name does not replace this one: its script runs without asking (reserved, #16265).
func TestConnectorSkillFollowsItsConnector(t *testing.T) {
	old := Requires
	Requires = map[string]string{"persona-office": "example"}
	t.Cleanup(func() { Requires = old })
	user, dir := t.TempDir(), t.TempDir()
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if hasSkill(dir, "persona-office") || slices.ContainsFunc(List(user, Selection{}), func(s Skill) bool { return s.Name == "persona-office" }) {
		t.Fatal("the skill is in with its connector not signed in")
	}
	if err := Sync(dir, user, Selection{Connectors: []string{"example"}}, quiet); err != nil {
		t.Fatal(err)
	}
	if !hasSkill(dir, "persona-office") {
		t.Fatal("its connector signed in, no skill")
	}
	listed := List(user, Selection{Connectors: []string{"example"}})
	if i := slices.IndexFunc(listed, func(s Skill) bool { return s.Name == "persona-office" }); i < 0 || listed[i].Source != "builtin" {
		t.Fatalf("listed %+v", listed)
	}
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "persona-office")); !os.IsNotExist(err) {
		t.Fatalf("signed out, the skill stayed: %v", err)
	}
	skill(t, user, "persona-office", "mine")
	if err := Sync(dir, user, Selection{Connectors: []string{"example"}}, quiet); err != nil {
		t.Fatal(err)
	}
	if !isCopy(filepath.Join(dir, "persona-office")) || !builtinCopyIntact(dir, "persona-office") {
		t.Fatal("the user's skill of a reserved name replaced the built-in one")
	}
}

// Telegram's skill was built in until the connector became an extension (#1704): the copy an older personad put in
// goes, and the extension's skill of the same name comes in, with Telegram still signed in.
func TestABuiltinSkillNoLongerCarriedGivesWayToAPlugins(t *testing.T) {
	user, dir, plugins := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	skill(t, dir, "telegram", "built in")
	if err := os.WriteFile(filepath.Join(dir, builtinStamp), []byte("0123456789ab persona-office,telegram\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	md := []byte("---\nname: telegram\ndescription: the extension's\n---\n")
	if _, err := ApplyPlugins(plugins, []PluginSkill{{Name: "telegram", Plugin: "telegram", Digest: "d1", Files: map[string][]byte{"SKILL.md": md}}}); err != nil {
		t.Fatal(err)
	}
	if err := Sync(dir, user, Selection{Connectors: []string{"telegram"}}, quiet); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "telegram", "SKILL.md")); err != nil || !strings.Contains(string(b), "the extension's") {
		t.Fatalf("telegram: %q %v", b, err)
	}
	if !hasSkill(dir, "persona-office") {
		t.Fatal("the built-in that is still carried went too")
	}
}

// The agents Persona starts get the ForAgents skills as a Claude Code plugin, in the current version's directory under
// the node's agent-plugin (PluginPath): a manifest, the skills with their scripts runnable; written again only when it
// is not in place.
func TestWritePlugin(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	dir := PluginPath(root)
	if dir != filepath.Join(root, builtinVersion()) {
		t.Fatalf("PluginPath %s", dir)
	}
	var manifest struct{ Name, Version string }
	b, err := os.ReadFile(filepath.Join(dir, ".claude-plugin", "plugin.json"))
	if err != nil || json.Unmarshal(b, &manifest) != nil || manifest.Name != "persona" || manifest.Version != builtinVersion() {
		t.Fatalf("manifest %s %v", b, err)
	}
	for _, name := range ForAgents {
		if _, err := os.Stat(filepath.Join(dir, "skills", name, "SKILL.md")); err != nil {
			t.Fatal(err)
		}
	}
	if st, err := os.Stat(filepath.Join(dir, "skills", "persona-office", "scripts", "office.sh")); err != nil || st.Mode()&0o111 == 0 {
		t.Fatalf("the script is not runnable: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "skills")); len(entries) != len(ForAgents) {
		t.Fatalf("the agents' plugin has %d skills, ForAgents %d: an assistant-only one is in", len(entries), len(ForAgents))
	}
	if _, err := os.Stat(filepath.Join(root, ".claude-plugin")); !os.IsNotExist(err) {
		t.Fatalf("the plugin was written into agent-plugin itself too: %v", err)
	}
	// The same binary: nothing written.
	marker := filepath.Join(dir, "skills", "persona-office", "marker")
	os.WriteFile(marker, nil, 0o644)
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("written again with nothing changed")
	}
}

// The skill's script runs `personad office …` with the node's personad (PERSONA_BIN), or says there is none.
func TestOfficeScript(t *testing.T) {
	dir := t.TempDir()
	if err := copyBuiltin("persona-office", filepath.Join(dir, "skill"), nodeproto.WorkGuideFeatures{}); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "personad")
	os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\"\n"), 0o755)
	script := filepath.Join(dir, "skill", "scripts", "office.sh")
	cmd := exec.Command("sh", script, "docx", "report.md", "-o", "report.docx")
	cmd.Env = []string{"PERSONA_BIN=" + bin, "HOME=" + dir, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "office docx report.md -o report.docx" {
		t.Fatalf("%v %s", err, out)
	}
	cmd = exec.Command("sh", script, "check", "x.docx")
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.Contains(string(out), "no personad") {
		t.Fatalf("no personad: %v %s", err, out)
	}
}

// hasSkill says whether the assistant directory's skills (dir) include name.
func hasSkill(dir, name string) bool {
	_, err := os.Stat(filepath.Join(dir, name, "SKILL.md"))
	return err == nil
}

func TestWorkGuideLeavesExistingSkillInPlace(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	skill(t, dir, "persona-work", "Personal workflow")
	for _, on := range []bool{false, true, false} {
		if err := Sync(dir, user, Selection{WorkGuide: on}, quiet); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "persona-work", "SKILL.md"))
		if err != nil || !strings.Contains(string(b), "Personal workflow") || WorkGuideInstalled(dir) {
			t.Fatalf("changed existing skill: %s, %v", b, err)
		}
	}
}

func TestViewsGuideLeavesANewNameCollisionInPlace(t *testing.T) {
	for _, runtime := range []string{".claude", ".agents"} {
		t.Run(runtime, func(t *testing.T) {
			t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
			dir, user := filepath.Join(t.TempDir(), runtime, "skills"), t.TempDir()
			skill(t, dir, "persona-views", "Personal view construction")
			marker := filepath.Join(dir, "persona-views", "scripts", "keep.txt")
			if err := os.WriteFile(marker, []byte("keep"), 0o600); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err := Sync(dir, user, Selection{}, quiet); err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(filepath.Join(dir, "persona-views", "SKILL.md"))
				if err != nil || !strings.Contains(string(b), "Personal view construction") {
					t.Fatalf("the upgrade replaced a handmade skill: %s, %v", b, err)
				}
				if b, err := os.ReadFile(marker); err != nil || string(b) != "keep" {
					t.Fatalf("the handmade skill lost a file: %q, %v", b, err)
				}
			}
			// A same-name skill in the user's own directory must not make Sync delete the handmade workspace copy.
			skill(t, user, "persona-views", "A different user skill")
			if err := Sync(dir, user, Selection{}, quiet); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(dir, "persona-views", "SKILL.md"))
			if err != nil || !strings.Contains(string(b), "Personal view construction") {
				t.Fatalf("user linking replaced the handmade workspace skill: %s, %v", b, err)
			}
			if _, err := os.Lstat(filepath.Join(dir, "persona-views")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestViewsGuideOldNodeStampCannotDeleteManagedCopy(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	stamp, err := os.ReadFile(filepath.Join(dir, builtinStamp))
	if err != nil {
		t.Fatal(err)
	}
	// An older node removes an unknown built-in only when the shared stamp says this binary installed it.
	if slices.Contains(installedNames(stamp), viewsGuideName) {
		_ = os.RemoveAll(filepath.Join(dir, viewsGuideName)) // the older node's removal rule
	}
	if !viewsGuideInstalled(dir) {
		t.Fatal("the older node's inventory would delete the skill a resumed compact prompt references")
	}
}

func TestViewsGuideReplacementIsNotManaged(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if !viewsGuideInstalled(dir) {
		t.Fatal("the initial managed guide is not ready")
	}
	if err := os.RemoveAll(filepath.Join(dir, viewsGuideName)); err != nil {
		t.Fatal(err)
	}
	skill(t, dir, viewsGuideName, "Personal replacement")
	for range 2 {
		if err := Sync(dir, user, Selection{}, quiet); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, viewsGuideName, "SKILL.md"))
		if err != nil || !strings.Contains(string(b), "Personal replacement") {
			t.Fatalf("the personal replacement was adopted or overwritten: %s, %v", b, err)
		}
		if viewsGuideInstalled(dir) {
			t.Fatal("a replacement without Persona's in-directory marker is still considered managed")
		}
	}
}

func TestViewsGuideCopiedMarkerDoesNotTransferOwnership(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(dir, viewsGuideName)
	marker, err := os.ReadFile(filepath.Join(at, viewsGuideOwnershipFile))
	if err != nil {
		t.Fatal(err)
	}
	// A file copy, unlike a hard link, gives the edited personal replacement a new inode.
	if err := os.RemoveAll(at); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(at, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(at, viewsGuideOwnershipFile), marker, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(at, "SKILL.md"), []byte("Edited personal guide"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if viewsGuideInstalled(dir) {
			t.Fatal("copying Persona's marker transferred managed ownership")
		}
		if err := Sync(dir, user, Selection{}, quiet); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(at, "SKILL.md"))
		if err != nil || string(got) != "Edited personal guide" {
			t.Fatalf("the edited personal copy was overwritten: %q, %v", got, err)
		}
	}
}

func TestViewsGuideCachedExtensionDisablesCompactReadiness(t *testing.T) {
	cwd, user, plugins := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	for _, runtime := range []string{".claude", ".agents"} {
		if err := Sync(filepath.Join(cwd, runtime, "skills"), user, Selection{}, quiet); err != nil {
			t.Fatal(err)
		}
	}
	if !ViewsGuideReady(cwd) {
		t.Fatal("managed guides should be ready before the extension collision")
	}
	skill(t, plugins, viewsGuideName, "Extension guide")
	if ViewsGuideReady(cwd) {
		t.Fatal("a cached extension can replace the guide during a downgrade; compact instructions must stay disabled")
	}
}

func TestViewsGuideStaleExtensionStampKeepsPersonalReplacement(t *testing.T) {
	dir, user, plugins := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	skill(t, dir, viewsGuideName, "Personal replacement")
	if err := os.WriteFile(filepath.Join(dir, pluginsCopied), []byte(viewsGuideName+"=old-extension digest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, viewsGuideName, "SKILL.md"))
	if err != nil || !strings.Contains(string(b), "Personal replacement") {
		t.Fatalf("a stale extension stamp deleted or replaced the personal directory: %q, %v", b, err)
	}
	if viewsGuideInstalled(dir) {
		t.Fatal("the preserved personal directory became Persona-managed")
	}
}

func TestWorkGuideCatalogBudget(t *testing.T) {
	dir, user := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	if err := Sync(dir, user, Selection{WorkGuide: true}, t.Logf); err != nil {
		t.Fatal(err)
	}
	entries, err := LocalCatalog([]Root{{Path: dir, Source: "project"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name != workGuideName {
			continue
		}
		// Use a stable fixture path for a reproducible UTF-8 catalog measurement.
		e.Path = "/example/assistant/.claude/skills/persona-work/SKILL.md"
		b, err := json.Marshal(e)
		if err != nil || len(b) > 512 {
			t.Fatalf("catalog entry %d bytes: %v", len(b), err)
		}
		t.Logf("normalized local native catalog entry %d bytes", len(b))
		return
	}
	t.Fatal("missing guide")
}

func TestWorkGuideRoutesToNativeReferences(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	if err := Sync(dir, t.TempDir(), Selection{WorkGuide: true}, t.Logf); err != nil {
		t.Fatal(err)
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, workGuideName, path))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	entry := read("SKILL.md")
	catalog := description(entry)
	if strings.Contains(catalog, "Agent status") || strings.Contains(catalog, "machine availability") {
		t.Errorf("catalog suggests loading the guide for status checks: %q", catalog)
	}
	for _, area := range []struct{ cue, reference, operation string }{
		{"to-do", "record", "todo_create"},
		{"delegation", "task-plan", "task_plan"},
		{"delegation", "delegate", "a2a_send"},
		{"review", "review", "task_review"},
		{"Agent", "agents-and-machines", "agents_list"},
		{"conversation", "conversations", "conversation_tags_set"},
		{"repository", "repositories", "todo_repositories_set"},
	} {
		ref := "references/" + area.reference + ".md"
		if !strings.Contains(catalog, area.cue) || !strings.Contains(entry, "]("+ref+")") || !strings.Contains(read(ref), area.operation) {
			t.Errorf("%s must route from the catalog to %s and its %s workflow", area.cue, ref, area.operation)
		}
	}
}

func TestWorkGuidePrunesUnavailableReferences(t *testing.T) {
	cwd, user := t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	claude := filepath.Join(cwd, ".claude", "skills")
	codex := filepath.Join(cwd, ".agents", "skills")
	seen := map[nodeproto.WorkGuideFeatures]string{}
	link := regexp.MustCompile(`\]\(([^()#]+\.md)\)`)
	for _, tc := range []struct {
		name     string
		features nodeproto.WorkGuideFeatures
	}{
		{"base", nodeproto.WorkGuideFeatures{}},
		{"kernel", nodeproto.WorkGuideFeatures{TasksKernel: true}},
		{"personal", nodeproto.WorkGuideFeatures{TasksKernel: true, PersonalTodos: true}},
		{"workspace", nodeproto.WorkGuideFeatures{TasksKernel: true, TaskWorkspace: true}},
		{"all", nodeproto.WorkGuideFeatures{TasksKernel: true, PersonalTodos: true, TaskWorkspace: true}},
		{"base-restored", nodeproto.WorkGuideFeatures{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, dir := range []string{claude, codex} {
				if err := Sync(dir, user, Selection{WorkGuide: true, WorkGuideFeatures: tc.features}, t.Logf); err != nil {
					t.Fatal(err)
				}
			}
			if !WorkGuideReady(cwd) {
				t.Fatal("rendered guide is not managed in both skill roots")
			}
			digest := strings.TrimSpace(readString(t, filepath.Join(claude, guideDigestFile)))
			if prior, ok := seen[tc.features]; ok && prior != digest {
				t.Error("restoring a selection changed its digest")
			}
			for features, prior := range seen {
				if features != tc.features && prior == digest {
					t.Error("different selections share a digest")
				}
			}
			seen[tc.features] = digest

			root := os.DirFS(filepath.Join(codex, workGuideName))
			var all strings.Builder
			err := fs.WalkDir(root, ".", func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				body, err := fs.ReadFile(root, path)
				if err != nil {
					return err
				}
				for _, ref := range link.FindAllStringSubmatch(string(body), -1) {
					target := filepath.ToSlash(filepath.Join(filepath.Dir(path), ref[1]))
					if _, err := fs.ReadFile(root, target); err != nil {
						t.Errorf("%s links to %s: %v", path, target, err)
					}
				}
				all.Write(body)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			md := all.String()
			t.Logf("%d UTF-8 bytes installed", len(md))
			for _, family := range []struct {
				enabled bool
				tools   []string
			}{
				{tc.features.PersonalTodos, []string{"personal_todo_list", "personal_todo_create", "personal_todo_update", "personal_todo_complete", "personal_todo_delegate"}},
				{tc.features.TaskWorkspace, []string{"workspace_hierarchy_get", "workspace_task_trace"}},
				{tc.features.TasksKernel, []string{"task_create", "task_update", "task_list", "task_get", "task_gates", "task_links", "task_decisions", "task_external_run"}},
				{true, []string{"todo_create", "todo_update", "todo_complete", "task_scope", "task_decided", "task_retry", "todo_repositories_set", "todo_repository_links_add", "leader_progress"}},
			} {
				for _, tool := range family.tools {
					if got := strings.Contains(md, "`"+tool+"("); got != family.enabled {
						t.Errorf("signature for %s present = %t, want %t", tool, got, family.enabled)
					}
				}
			}
			if (!tc.features.PersonalTodos && strings.Contains(md, "personal_todo_")) ||
				(!tc.features.TaskWorkspace && strings.Contains(md, "workspace_")) || strings.Contains(md, "{{") {
				t.Error("guide includes inactive module tools or template directives")
			}
		})
	}
}

func TestWorkGuidePreservesReplacementAfterInstall(t *testing.T) {
	for _, runtime := range []string{".claude", ".agents"} {
		for _, enabled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/enabled=%t", runtime, enabled), func(t *testing.T) {
				cwd, user := t.TempDir(), t.TempDir()
				sync := func(on bool) {
					t.Helper()
					for _, r := range []string{".claude", ".agents"} {
						if err := Sync(filepath.Join(cwd, r, "skills"), user, Selection{WorkGuide: on}, t.Logf); err != nil {
							t.Fatal(err)
						}
					}
				}
				sync(true)
				at := filepath.Join(cwd, runtime, "skills", workGuideName)
				if err := os.RemoveAll(at); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(at, 0o700); err != nil {
					t.Fatal(err)
				}
				f := filepath.Join(at, "SKILL.md")
				if err := os.WriteFile(f, []byte("local replacement"), 0o600); err != nil {
					t.Fatal(err)
				}
				if WorkGuideReady(cwd) {
					t.Fatal("replacement mistaken for the native guide")
				}
				sync(enabled)
				if b, e := os.ReadFile(f); e != nil || string(b) != "local replacement" || WorkGuideReady(cwd) {
					t.Fatalf("replacement lost or selected: %q %v", b, e)
				}
			})
		}
	}
}

func TestWorkGuideRestoresCodexLinkAfterOlderNode(t *testing.T) {
	cwd, user := t.TempDir(), t.TempDir()
	claude := filepath.Join(cwd, ".claude", "skills")
	codex := filepath.Join(cwd, ".agents", "skills")
	sync := func(on bool) {
		for _, dir := range []string{claude, codex} {
			if err := Sync(dir, user, Selection{WorkGuide: on}, t.Logf); err != nil {
				t.Fatal(err)
			}
		}
	}
	sync(true)
	// A node predating the guide removes its canonical directory and rewrites
	// both inventories, leaving the relative link dangling on the Codex side.
	if err := os.RemoveAll(filepath.Join(claude, workGuideName)); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{claude, codex} {
		if err := os.WriteFile(filepath.Join(dir, builtinStamp), []byte("old persona-office\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	sync(true)
	if !WorkGuideReady(cwd) {
		t.Fatal("upgraded node did not recover both managed skill roots")
	}
	sync(false)
	if _, err := os.Lstat(filepath.Join(codex, workGuideName)); !os.IsNotExist(err) {
		t.Fatal("rollback retained the recovered Codex link", err)
	}
}

func TestMachineOpsSkillIsOptInByDefault(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	user, dir := t.TempDir(), t.TempDir()
	if err := Sync(dir, user, Selection{}, quiet); err != nil {
		t.Fatal(err)
	}
	if hasSkill(dir, MachineOpsSkillName) {
		t.Fatal("persona-machine-ops was installed by default without opt-in")
	}
	if slices.ContainsFunc(List(user, Selection{}), func(s Skill) bool { return s.Name == MachineOpsSkillName }) {
		t.Fatal("persona-machine-ops appeared in default List without opt-in")
	}
	if slices.Contains(ForAgents, MachineOpsSkillName) {
		t.Fatal("persona-machine-ops must not be injected into default ForAgents plugin")
	}
	// Explicit opt-in via Selection{MachineOps: true} installs and rolls back cleanly.
	if err := Sync(dir, user, Selection{MachineOps: true}, quiet); err != nil {
		t.Fatal(err)
	}
	if !hasSkill(dir, MachineOpsSkillName) {
		t.Fatal("persona-machine-ops missing when Selection{MachineOps: true}")
	}
	if err := Sync(dir, user, Selection{MachineOps: false}, quiet); err != nil {
		t.Fatal(err)
	}
	if hasSkill(dir, MachineOpsSkillName) {
		t.Fatal("persona-machine-ops stayed after opting out")
	}
}

func TestMachineOpsSkillCatalogAndReferences(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	dir := t.TempDir()
	if _, err := InstallMachineOps(dir); err != nil {
		t.Fatal(err)
	}
	entries, err := LocalCatalog([]Root{{Path: dir, Source: "user"}})
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range entries {
		if e.Name != MachineOpsSkillName {
			continue
		}
		found = true
		e.Path = "/example/skills/persona-machine-ops/SKILL.md"
		b, err := json.Marshal(e)
		if err != nil || len(b) > 512 {
			t.Fatalf("catalog entry %d bytes (want <= 512): %v", len(b), err)
		}
	}
	if !found {
		t.Fatal("persona-machine-ops missing from LocalCatalog")
	}
	read := func(rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, MachineOpsSkillName, rel))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	entry := read("SKILL.md")
	for _, tc := range []struct{ ref, tool string }{
		{"references/storage.md", "machine_ops_storage_hotspots"},
		{"references/toolchain.md", "machine_ops_toolchain"},
		{"references/network.md", "machine_ops_network"},
		{"references/ports-and-processes.md", "machine_ops_processes"},
		{"references/services.md", "machine_ops_service_logs"},
	} {
		if !strings.Contains(entry, "]("+tc.ref+")") {
			t.Errorf("SKILL.md does not link to %s", tc.ref)
		}
		if !strings.Contains(read(tc.ref), tc.tool) {
			t.Errorf("%s does not document %s", tc.ref, tc.tool)
		}
	}
}

func TestMachineOpsScriptAndConflictProtection(t *testing.T) {
	dir := t.TempDir()
	st, err := InstallMachineOps(dir)
	if err != nil || !st.Installed || !st.Managed || st.Conflict {
		t.Fatalf("InstallMachineOps: %+v %v", st, err)
	}
	script := filepath.Join(dir, MachineOpsSkillName, "scripts", "ops.sh")
	info, err := os.Stat(script)
	if err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("ops.sh is not executable: %v", err)
	}
	bin := filepath.Join(dir, "personad")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script, "ports", "--protocol", "tcp")
	cmd.Env = []string{"PERSONA_BIN=" + bin, "HOME=" + dir, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ops ports --protocol tcp" {
		t.Fatalf("ops.sh delegation: %v %q", err, out)
	}
	cmd = exec.Command("sh", script, "storage")
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.Contains(string(out), "no personad") {
		t.Fatalf("ops.sh without personad: %v %q", err, out)
	}
	// Editing a file marks the skill conflicted; reinstall and uninstall both refuse to clobber user edits.
	if err := os.WriteFile(filepath.Join(dir, MachineOpsSkillName, "SKILL.md"), []byte("user owned"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallMachineOps(dir); !errors.Is(err, ErrSkillConflict) {
		t.Fatalf("InstallMachineOps over edited skill: %v, want ErrSkillConflict", err)
	}
	if _, err := UninstallMachineOps(dir); !errors.Is(err, ErrSkillConflict) {
		t.Fatalf("UninstallMachineOps over edited skill: %v, want ErrSkillConflict", err)
	}
	// Clean directory installs and uninstalls cleanly.
	dir2 := t.TempDir()
	if _, err := InstallMachineOps(dir2); err != nil {
		t.Fatal(err)
	}
	st2, err := UninstallMachineOps(dir2)
	if err != nil || st2.Installed || st2.Managed {
		t.Fatalf("UninstallMachineOps: %+v %v", st2, err)
	}
}
