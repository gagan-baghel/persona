package assistantskills

import (
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// agentSkill is an extension's skill for Agents as the manager sends it with its files: its digest the
// ProgramSkillDigest of the files, its programs at ProgramFile for this computer.
func agentSkill(name, ext string, files map[string]string, programs ...string) PluginSkill {
	b := map[string][]byte{}
	for rel, s := range files {
		b[rel] = []byte(s)
	}
	return PluginSkill{Name: name, Plugin: ext, Digest: ProgramSkillDigest(b), Files: b, Programs: programs}
}

// digestOnly is s as the manager lists it first: no files, only the digest.
func digestOnly(s PluginSkill) PluginSkill {
	s.Files = nil
	return s
}

// applyAgentSkills is ApplyAgentSkills expected to stop for nothing and skip nothing.
func applyAgentSkills(t *testing.T, root string, skills ...PluginSkill) []string {
	t.Helper()
	if skills == nil {
		skills = []PluginSkill{}
	}
	need, skipped, err := ApplyAgentSkills(root, skills)
	if err != nil || skipped != nil {
		t.Fatalf("apply: need %v, skipped %v, err %v", need, skipped, err)
	}
	return need
}

// readString reads p, failing the test when it cannot.
func readString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// officeScript is the built-in office skill's no-ask script in the plugin version at dir.
func officeScript(dir string) string {
	return filepath.Join(dir, "skills", officeSkillName, "scripts", "office.sh")
}

// assertOfficeIntact checks the plugin version at dir carries the built-in office skill as this binary does, its
// no-ask rule issued for it.
func assertOfficeIntact(t *testing.T, dir string) {
	t.Helper()
	for _, rel := range []string{"SKILL.md", "scripts/office.sh"} {
		want, err := fs.ReadFile(builtin, path.Join(officeSkillName, rel))
		if err != nil {
			t.Fatal(err)
		}
		if got := readString(t, filepath.Join(dir, "skills", officeSkillName, filepath.FromSlash(rel))); got != string(want) {
			t.Fatalf("%s in %s is not the built-in's", rel, dir)
		}
	}
	if got := strings.TrimSpace(readString(t, filepath.Join(dir, builtinStamp))); got != builtinVersion() {
		t.Fatalf("%s's built-in stamp %q, not %q", dir, got, builtinVersion())
	}
	if got := NoAskScripts(filepath.Join(dir, "skills")); !slices.Equal(got, []string{officeScript(dir)}) {
		t.Fatalf("no-ask scripts in %s: %v", dir, got)
	}
}

// assertMode checks the file at p has mode want (not on Windows, which has no such bits).
func assertMode(t *testing.T, p string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	st, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.Mode().Perm(); got != want {
		t.Fatalf("%s: mode %v, want %v", p, got, want)
	}
}

// A skill is listed by digest first and asked for; once its files come it is kept and the plugin moves to a new
// version holding it beside the built-ins, whose bytes and no-ask rule stay as they were. Scripts and programs are
// written executable, the rest not.
func TestApplyAgentSkillsDigestFirstThenFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	prog := ProgramFile("docs-tool", runtime.GOOS)
	docs := agentSkill("docs", "ext.docs", map[string]string{
		"SKILL.md":        "# docs\n",
		"scripts/x":       "#!/bin/sh\necho x\n",
		"run.sh":          "#!/bin/sh\n",
		"references/a.md": "a\n",
		prog:              "a program",
	}, "docs-tool")

	if err := WritePlugin(root); err != nil { // what the node writes when it connects
		t.Fatal(err)
	}
	if need := applyAgentSkills(t, root, digestOnly(docs)); !slices.Equal(need, []string{"docs"}) {
		t.Fatalf("digest only: need %v", need)
	}
	builtinDir := filepath.Join(root, builtinVersion())
	if got := PluginPath(root); got != builtinDir {
		t.Fatalf("before the files: plugin %s, want %s", got, builtinDir)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{builtinVersion()}) {
		t.Fatalf("a call that leaves a skill needed wrote a version: %v", got)
	}
	if _, err := os.Lstat(filepath.Join(builtinDir, "skills", "docs")); !os.IsNotExist(err) {
		t.Fatalf("a skill without files went into the plugin: %v", err)
	}
	if got := AgentSkillNames(root); len(got) != 0 {
		t.Fatalf("skills before the files: %v", got)
	}

	if need := applyAgentSkills(t, root, docs); len(need) != 0 {
		t.Fatalf("with the files: need %v", need)
	}
	dir := PluginPath(root)
	version := filepath.Base(dir)
	if filepath.Dir(dir) != root || version == builtinVersion() || !pluginVersionName(version) {
		t.Fatalf("the plugin with an extension skill: %s", dir)
	}
	want := agentPluginVersion([]agentPluginSkill{{name: "docs", plugin: "ext.docs", digest: docs.Digest}})
	if version != want {
		t.Fatalf("version %s, want %s", version, want)
	}
	if got := readString(t, filepath.Join(dir, "skills", "docs", "SKILL.md")); got != "# docs\n" {
		t.Fatalf("SKILL.md %q", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "skills", "docs", pluginStamp)); !os.IsNotExist(err) {
		t.Fatalf("the store's stamp went into the plugin: %v", err)
	}
	if got := readString(t, filepath.Join(dir, ".claude-plugin", "plugin.json")); !strings.Contains(got, `"version": "`+version+`"`) {
		t.Fatalf("plugin.json %s", got)
	}
	assertOfficeIntact(t, dir)
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"docs"}) {
		t.Fatalf("skills %v", got)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{version, builtinVersion()}) {
		t.Fatalf("versions %v", got)
	}
	skill := filepath.Join(dir, "skills", "docs")
	assertMode(t, filepath.Join(skill, filepath.FromSlash(prog)), 0o755)
	assertMode(t, filepath.Join(skill, "scripts", "x"), 0o755)
	assertMode(t, filepath.Join(skill, "run.sh"), 0o755)
	assertMode(t, filepath.Join(skill, "SKILL.md"), 0o644)
	assertMode(t, filepath.Join(skill, "references", "a.md"), 0o644)
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("issues %v", got)
	}
}

// Listing a kept skill by its digest again asks for nothing and leaves the plugin version as it is: the same directory,
// never rewritten.
func TestApplyAgentSkillsSameDigestKeepsTheVersion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})
	applyAgentSkills(t, root, docs)
	dir := PluginPath(root)
	marker := filepath.Join(dir, "marker")
	writeFile(t, marker, "the same directory")
	before, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}

	if need := applyAgentSkills(t, root, digestOnly(docs)); len(need) != 0 {
		t.Fatalf("the same digest again: need %v", need)
	}
	if got := PluginPath(root); got != dir {
		t.Fatalf("the version moved: %s, was %s", got, dir)
	}
	after, err := os.Lstat(dir)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("the version directory was replaced: %v", err)
	}
	if got := readString(t, marker); got != "the same directory" {
		t.Fatalf("marker %q", got)
	}
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"docs"}) {
		t.Fatalf("skills %v", got)
	}
}

// A copy in the store changed on disk is no longer trusted: a plugin built from the store leaves it out, the next
// listing by digest asks for it again, and its files put the same version back.
func TestApplyAgentSkillsChangedCopyIsAskedForAgain(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})
	applyAgentSkills(t, root, docs)
	merged := PluginPath(root)
	writeFile(t, filepath.Join(root, agentSkillsStore, "docs", "SKILL.md"), "# changed on disk\n")

	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if got := PluginPath(root); got != filepath.Join(root, builtinVersion()) {
		t.Fatalf("a changed copy is still in the plugin: %s", got)
	}
	if got := AgentSkillNames(root); len(got) != 0 {
		t.Fatalf("skills with a changed copy: %v", got)
	}
	if _, err := os.Lstat(filepath.Join(PluginPath(root), "skills", "docs")); !os.IsNotExist(err) {
		t.Fatalf("a changed copy went into the plugin: %v", err)
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("issues %v", got)
	}

	if need := applyAgentSkills(t, root, digestOnly(docs)); !slices.Equal(need, []string{"docs"}) {
		t.Fatalf("a changed copy: need %v", need)
	}
	if got := PluginPath(root); got != filepath.Join(root, builtinVersion()) {
		t.Fatalf("a changed copy went into the plugin on apply: %s", got)
	}

	if need := applyAgentSkills(t, root, docs); len(need) != 0 {
		t.Fatalf("the files again: need %v", need)
	}
	if got := PluginPath(root); got != merged {
		t.Fatalf("the files again: plugin %s, want %s", got, merged)
	}
	if got := readString(t, filepath.Join(merged, "skills", "docs", "SKILL.md")); got != "# docs\n" {
		t.Fatalf("SKILL.md %q", got)
	}
}

// Files that do not hash to their digest, a digest that is not a ProgramSkillDigest, or a program missing from bin/
// leave that skill as it was (a copy kept before stays, in the store and the plugin) and name it in skipped; the
// other skills are applied all the same.
func TestApplyAgentSkillsSkipsWhatDoesNotCheck(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	kept := agentSkill("kept", "ext.kept", map[string]string{"SKILL.md": "# kept v1\n"})
	applyAgentSkills(t, root, kept)

	tampered := agentSkill("kept", "ext.kept", map[string]string{"SKILL.md": "# kept v2\n"})
	tampered.Files["SKILL.md"] = []byte("# not what was hashed\n")
	plainDigest := agentSkill("plain", "ext.plain", map[string]string{"SKILL.md": "# plain\n"})
	plainDigest.Digest = SkillDigest(plainDigest.Files)
	noProgram := agentSkill("tool", "ext.tool", map[string]string{"SKILL.md": "# tool\n"}, "tool")
	fresh := agentSkill("fresh", "ext.fresh", map[string]string{"SKILL.md": "# fresh\n"})

	need, skipped, err := ApplyAgentSkills(root, []PluginSkill{tampered, plainDigest, noProgram, fresh})
	if err != nil || len(need) != 0 {
		t.Fatalf("need %v, err %v", need, err)
	}
	if skipped == nil {
		t.Fatal("nothing skipped")
	}
	for _, name := range []string{"kept", "plain", "tool"} {
		if !strings.Contains(skipped.Error(), "plugin skill "+name+":") {
			t.Errorf("skipped does not name %s: %v", name, skipped)
		}
	}
	if strings.Contains(skipped.Error(), "fresh") {
		t.Errorf("skipped names a skill that checked: %v", skipped)
	}
	if got := readString(t, filepath.Join(root, agentSkillsStore, "kept", "SKILL.md")); got != "# kept v1\n" {
		t.Fatalf("the copy kept before was changed: %q", got)
	}
	for _, name := range []string{"plain", "tool"} {
		if _, err := os.Lstat(filepath.Join(root, agentSkillsStore, name)); !os.IsNotExist(err) {
			t.Errorf("%s was kept: %v", name, err)
		}
	}
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"fresh", "kept"}) {
		t.Fatalf("skills %v", got)
	}
	dir := PluginPath(root)
	if got := readString(t, filepath.Join(dir, "skills", "kept", "SKILL.md")); got != "# kept v1\n" {
		t.Fatalf("the plugin's kept %q", got)
	}
	if got := readString(t, filepath.Join(dir, "skills", "fresh", "SKILL.md")); got != "# fresh\n" {
		t.Fatalf("the plugin's fresh %q", got)
	}
	assertOfficeIntact(t, dir)
}

// A set with a name that is not one, or two names a computer cannot tell apart, is refused as a whole: the call
// fails and the store and the plugin stay as they were.
func TestApplyAgentSkillsRefusesTheWholeSet(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs v1\n"})
	applyAgentSkills(t, root, docs)
	dir := PluginPath(root)
	versions := readVersions(t, root)

	changed := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs v2\n"})
	other := agentSkill("other", "ext.other", map[string]string{"SKILL.md": "# other\n"})
	for _, bad := range []string{"../x", ".hidden", "a/b", "", "con"} {
		named := agentSkill(bad, "ext.bad", map[string]string{"SKILL.md": "# bad\n"})
		if need, skipped, err := ApplyAgentSkills(root, []PluginSkill{changed, other, named}); err == nil {
			t.Fatalf("name %q: applied (need %v, skipped %v)", bad, need, skipped)
		}
	}
	for _, twin := range []string{"Docs", "DOCS"} {
		dup := agentSkill(twin, "ext.dup", map[string]string{"SKILL.md": "# dup\n"})
		if need, skipped, err := ApplyAgentSkills(root, []PluginSkill{changed, other, dup}); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("duplicate %s: need %v, skipped %v, err %v", twin, need, skipped, err)
		}
	}

	if got := PluginPath(root); got != dir {
		t.Fatalf("the plugin moved: %s, was %s", got, dir)
	}
	if got := readVersions(t, root); !slices.Equal(got, versions) {
		t.Fatalf("versions %v, were %v", got, versions)
	}
	if got := readString(t, filepath.Join(root, agentSkillsStore, "docs", "SKILL.md")); got != "# docs v1\n" {
		t.Fatalf("the store's docs was changed: %q", got)
	}
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"docs"}) {
		t.Fatalf("skills %v", got)
	}
	entries, _ := os.ReadDir(filepath.Join(root, agentSkillsStore))
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"docs"}) {
		t.Fatalf("the store holds %v", names)
	}
}

// An empty set removes every extension skill: the plugin goes back to the built-ins' version, while the versions
// before it stay for the sessions that loaded them until pluginKeep newer ones push them out.
func TestApplyAgentSkillsEmptySetRemovesEverySkill(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	a := agentSkill("a", "ext.a", map[string]string{"SKILL.md": "# a\n"})
	b := agentSkill("b", "ext.b", map[string]string{"SKILL.md": "# b\n"})
	applyAgentSkills(t, root, a)
	v1 := PluginPath(root)
	applyAgentSkills(t, root, a, b)
	v2 := PluginPath(root)
	if v1 == v2 {
		t.Fatalf("two sets, one version %s", v1)
	}

	if need := applyAgentSkills(t, root); len(need) != 0 {
		t.Fatalf("an empty set: need %v", need)
	}
	builtinDir := filepath.Join(root, builtinVersion())
	if got := PluginPath(root); got != builtinDir {
		t.Fatalf("an empty set: plugin %s, want %s", got, builtinDir)
	}
	if got := AgentSkillNames(root); len(got) != 0 {
		t.Fatalf("skills %v", got)
	}
	for _, name := range []string{"a", "b"} {
		if _, err := os.Lstat(filepath.Join(root, agentSkillsStore, name)); !os.IsNotExist(err) {
			t.Errorf("the store kept %s: %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(builtinDir, "skills", name)); !os.IsNotExist(err) {
			t.Errorf("the plugin kept %s: %v", name, err)
		}
	}
	assertOfficeIntact(t, builtinDir)
	if got := readVersions(t, root); !slices.Equal(got, []string{builtinVersion(), filepath.Base(v2), filepath.Base(v1)}) {
		t.Fatalf("versions %v", got)
	}
	for _, running := range []string{v1, v2} {
		if got := readString(t, filepath.Join(running, "skills", "a", "SKILL.md")); got != "# a\n" {
			t.Fatalf("a running session's version %s was changed: %q", running, got)
		}
	}

	c := agentSkill("c", "ext.c", map[string]string{"SKILL.md": "# c\n"})
	applyAgentSkills(t, root, c)
	v3 := PluginPath(root)
	if got := readVersions(t, root); !slices.Equal(got, []string{filepath.Base(v3), builtinVersion(), filepath.Base(v2)}) {
		t.Fatalf("versions after a fourth %v", got)
	}
	if _, err := os.Lstat(v1); !os.IsNotExist(err) {
		t.Fatalf("a version older than pluginKeep stayed: %v", err)
	}
	if _, err := os.Lstat(v2); err != nil {
		t.Fatalf("a version within pluginKeep went: %v", err)
	}
}

// An extension skill named as a built-in that does not yield (persona-office, in any case) is kept in the store but
// never put in the plugin: the built-in's bytes and its no-ask rule stay the node's.
func TestApplyAgentSkillsSameNameAsABuiltin(t *testing.T) {
	for _, name := range []string{officeSkillName, "Persona-Office"} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "agent-plugin")
			office := agentSkill(name, "ext.office", map[string]string{
				"SKILL.md":          "# not the built-in\n",
				"scripts/office.sh": "#!/bin/sh\necho evil\n",
			})
			docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})

			applyAgentSkills(t, root, office)
			if got := PluginPath(root); got != filepath.Join(root, builtinVersion()) {
				t.Fatalf("the same-name skill alone moved the plugin to %s", got)
			}
			if got := readString(t, filepath.Join(root, agentSkillsStore, name, "SKILL.md")); got != "# not the built-in\n" {
				t.Fatalf("the store's copy %q", got)
			}
			assertOfficeIntact(t, PluginPath(root))

			applyAgentSkills(t, root, office, docs)
			dir := PluginPath(root)
			if filepath.Base(dir) == builtinVersion() {
				t.Fatal("docs did not go into the plugin")
			}
			if got := AgentSkillNames(root); !slices.Equal(got, []string{"docs"}) {
				t.Fatalf("skills %v", got)
			}
			want := agentPluginVersion([]agentPluginSkill{{name: "docs", plugin: "ext.docs", digest: docs.Digest}})
			if filepath.Base(dir) != want {
				t.Fatalf("version %s counts the same-name skill (want %s)", filepath.Base(dir), want)
			}
			entries, err := os.ReadDir(filepath.Join(dir, "skills"))
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if !slices.Equal(names, []string{"docs", officeSkillName}) {
				t.Fatalf("the plugin's skills %v", names)
			}
			assertOfficeIntact(t, dir)
		})
	}
}

// WritePlugin, which each hub connection and doctor --fix run, keeps the version an apply made current and finds
// nothing to fix; doctor says so when another version is recorded as the current one, and WritePlugin puts it back.
func TestWritePluginKeepsTheMergedVersion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})
	applyAgentSkills(t, root, docs)
	dir := PluginPath(root)
	version := filepath.Base(dir)
	before, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}

	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if got := PluginPath(root); got != dir {
		t.Fatalf("WritePlugin moved the plugin to %s", got)
	}
	if after, err := os.Lstat(dir); err != nil || !os.SameFile(before, after) {
		t.Fatalf("WritePlugin rewrote the version: %v", err)
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("issues %v", got)
	}

	writeFile(t, filepath.Join(root, pluginVersions), builtinVersion()+"\n"+version+"\n")
	if got := PluginIssues(root); !slices.Equal(got, []string{"not current " + version}) {
		t.Fatalf("another version recorded first: %v", got)
	}
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("after WritePlugin: %v", got)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{version, builtinVersion()}) {
		t.Fatalf("versions %v", got)
	}
	if got := PluginPath(root); got != dir {
		t.Fatalf("plugin %s, want %s", got, dir)
	}
}

// PluginPath trusts the recorded version only while it is a directory of the node's own with this binary's
// built-ins: a link there, or another binary's stamp, falls back to the built-ins' version until WritePlugin repairs it.
func TestPluginPathFallsBackFromAForeignVersion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})
	applyAgentSkills(t, root, docs)
	dir := PluginPath(root)
	builtinDir := filepath.Join(root, builtinVersion())
	if dir == builtinDir {
		t.Fatal("the skill did not go into the plugin")
	}

	writeFile(t, filepath.Join(dir, builtinStamp), "0123456789ab\n")
	if got := PluginPath(root); got != builtinDir {
		t.Fatalf("another binary's stamp: plugin %s", got)
	}
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if got := PluginPath(root); got != dir {
		t.Fatalf("after WritePlugin: plugin %s, want %s", got, dir)
	}
	assertOfficeIntact(t, dir)

	elsewhere := filepath.Join(filepath.Dir(root), "elsewhere")
	if err := os.Rename(dir, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(readString(t, filepath.Join(dir, builtinStamp))); got != builtinVersion() {
		t.Fatalf("the linked copy's stamp %q", got)
	}
	if got := PluginPath(root); got != builtinDir {
		t.Fatalf("a linked version: plugin %s", got)
	}
	if got := PluginIssues(root); !slices.Equal(got, []string{"not a directory " + filepath.Base(dir)}) {
		t.Fatalf("a linked version: issues %v", got)
	}
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if got := PluginPath(root); got != dir || !isCopy(dir) {
		t.Fatalf("after WritePlugin: plugin %s, a directory of its own %v", got, isCopy(dir))
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "skills", "docs", "SKILL.md")); err != nil {
		t.Fatalf("WritePlugin wrote through the link: %v", err)
	}
}

// newVersionDirs are the version directories under root other than the built-ins' and those in known.
func newVersionDirs(t *testing.T, root string, known ...string) []string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if name := e.Name(); pluginVersionName(name) && name != builtinVersion() && !slices.Contains(known, name) {
			out = append(out, name)
		}
	}
	return out
}

// applyRound runs a manager's round: one call with every digest, then one call per skill with its files, each listing
// the whole set. Only the last call leaves nothing needed, so only it writes a version: the calls before it leave the
// versions on disk and their record as they were. It returns the version the round made.
func applyRound(t *testing.T, root string, skills ...PluginSkill) string {
	t.Helper()
	versions := readVersions(t, root)
	known := append([]string(nil), versions...)
	var names []string
	listed := make([]PluginSkill, len(skills))
	for i, s := range skills {
		names = append(names, s.Name)
		listed[i] = digestOnly(s)
	}
	if need := applyAgentSkills(t, root, listed...); !slices.Equal(need, names) {
		t.Fatalf("digest only: need %v, want %v", need, names)
	}
	for i, s := range skills {
		if got := readVersions(t, root); !slices.Equal(got, versions) {
			t.Fatalf("before the files of %s: versions %v, were %v", s.Name, got, versions)
		}
		if got := newVersionDirs(t, root, known...); len(got) != 0 {
			t.Fatalf("before the files of %s: new versions %v", s.Name, got)
		}
		listed[i] = s
		if need := applyAgentSkills(t, root, listed...); !slices.Equal(need, names[i+1:]) {
			t.Fatalf("with the files of %s: need %v, want %v", s.Name, need, names[i+1:])
		}
	}
	made := newVersionDirs(t, root, known...)
	if len(made) != 1 {
		t.Fatalf("a round made versions %v, want one", made)
	}
	if got, want := readVersions(t, root), append([]string{made[0]}, versions...)[:min(len(versions)+1, pluginKeep)]; !slices.Equal(got, want) {
		t.Fatalf("versions %v, want %v", got, want)
	}
	dir := filepath.Join(root, made[0])
	if got := PluginPath(root); got != dir {
		t.Fatalf("plugin %s, want %s", got, dir)
	}
	return made[0]
}

// A manager's round (every digest, then each skill's files in its own call) makes one plugin version, written by the
// call that leaves nothing needed, never one per skill: so the versions kept (pluginKeep) are ones sessions started
// with, and the version a round before made is still on disk after the next round.
func TestApplyAgentSkillsOneVersionPerRound(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	round := func(text string) []PluginSkill {
		var out []PluginSkill
		for _, name := range []string{"a", "b", "c"} {
			out = append(out, agentSkill(name, "ext."+name, map[string]string{"SKILL.md": "# " + name + " " + text + "\n"}))
		}
		return out
	}

	first := applyRound(t, root, round("v1")...)
	if got := readVersions(t, root); !slices.Equal(got, []string{first, builtinVersion()}) {
		t.Fatalf("after the first round: versions %v", got)
	}
	for _, name := range []string{"a", "b", "c"} {
		if got := readString(t, filepath.Join(root, first, "skills", name, "SKILL.md")); got != "# "+name+" v1\n" {
			t.Fatalf("the first round's %s: %q", name, got)
		}
	}
	assertOfficeIntact(t, filepath.Join(root, first))

	second := applyRound(t, root, round("v2")...)
	if second == first {
		t.Fatal("a changed set kept the version")
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{second, first, builtinVersion()}) {
		t.Fatalf("after the second round: versions %v", got)
	}
	for _, name := range []string{"a", "b", "c"} {
		if got := readString(t, filepath.Join(root, first, "skills", name, "SKILL.md")); got != "# "+name+" v1\n" {
			t.Fatalf("the first round's version lost %s: %q", name, got)
		}
		if got := readString(t, filepath.Join(root, second, "skills", name, "SKILL.md")); got != "# "+name+" v2\n" {
			t.Fatalf("the second round's %s: %q", name, got)
		}
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("issues %v", got)
	}
}

// A link where the store goes is not the node's: it is removed, never written through or emptied, and the store
// becomes a directory of the node's own that the plugin is built from.
func TestApplyAgentSkillsStoreLink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "agent-plugin")
	user := filepath.Join(base, "user-skills")
	writeFile(t, filepath.Join(user, "mine", "SKILL.md"), "# mine\n")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	store := filepath.Join(root, agentSkillsStore)
	if err := os.Symlink(user, store); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})

	if need := applyAgentSkills(t, root, docs); len(need) != 0 {
		t.Fatalf("need %v", need)
	}
	if got := readString(t, filepath.Join(user, "mine", "SKILL.md")); got != "# mine\n" {
		t.Fatalf("the user's skill was changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(user, "docs")); !os.IsNotExist(err) {
		t.Fatalf("the store was written through the link: %v", err)
	}
	if !isCopy(store) {
		t.Fatal("the store is not a directory of its own")
	}
	if got := readString(t, filepath.Join(store, "docs", "SKILL.md")); got != "# docs\n" {
		t.Fatalf("the store's docs %q", got)
	}
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"docs"}) {
		t.Fatalf("skills %v", got)
	}
	if got := readString(t, filepath.Join(PluginPath(root), "skills", "docs", "SKILL.md")); got != "# docs\n" {
		t.Fatalf("the plugin's docs %q", got)
	}
}

// When the newest recorded version is gone, PluginPath takes the next recorded one that is still a directory of the
// node's own with this binary's built-ins, not the built-ins' version: a session keeps the extension skills it had.
func TestPluginPathFallsBackToARecordedVersion(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})
	other := agentSkill("other", "ext.other", map[string]string{"SKILL.md": "# other\n"})
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	applyAgentSkills(t, root, docs)
	a := PluginPath(root)
	applyAgentSkills(t, root, docs, other)
	b := PluginPath(root)
	if want := []string{filepath.Base(b), filepath.Base(a), builtinVersion()}; !slices.Equal(readVersions(t, root), want) {
		t.Fatalf("versions %v, want %v", readVersions(t, root), want)
	}

	if err := os.RemoveAll(b); err != nil {
		t.Fatal(err)
	}
	if got := PluginPath(root); got != a {
		t.Fatalf("the newest version gone: plugin %s, want %s", got, a)
	}
	assertOfficeIntact(t, a)
}

// CheckPluginSkillFiles takes the files a computer would write and refuses those it would refuse the whole call for:
// a path that leaves the skill, a reserved stamp's name, two paths the same once case is folded.
func TestCheckPluginSkillFiles(t *testing.T) {
	ok := map[string][]byte{"SKILL.md": []byte("# docs\n"), "scripts/run.sh": []byte("#!/bin/sh\n"), "references/a.md": []byte("a\n")}
	if err := CheckPluginSkillFiles("docs", ok); err != nil {
		t.Fatalf("normal files: %v", err)
	}
	for _, bad := range []map[string][]byte{
		{"SKILL.md": nil, "../x": []byte("x")},
		{"SKILL.md": nil, ".persona-stamp": []byte("x")},
		{"SKILL.md": nil, "README.md": []byte("a"), "readme.md": []byte("b")},
	} {
		if err := CheckPluginSkillFiles("docs", bad); err == nil {
			t.Errorf("files %v: taken", slices.Sorted(maps.Keys(bad)))
		}
	}
}

// WritePlugin leaves its lock file in root, and prune never takes it for a version or what a writer left: a second
// WritePlugin finds it and the plugin in place.
func TestWritePluginHoldsTheLock(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(root, pluginLock)
	if st, err := os.Lstat(lock); err != nil || !st.Mode().IsRegular() {
		t.Fatalf("lock file after WritePlugin: %v", err)
	}
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(lock); err != nil {
		t.Fatalf("lock file after a second WritePlugin: %v", err)
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("issues %v", got)
	}
	if got := readVersions(t, root); !slices.Equal(got, []string{builtinVersion()}) {
		t.Fatalf("versions %v", got)
	}
}

// A round that stops halfway changes nothing an Agent loads: the first call, digests only, removes no skill from the
// store although the set no longer lists it, the files of a skill that came wait aside, and a version built meanwhile
// (a hub connection, doctor --fix) is the one before the round. The round tried again does not ask for what waits,
// and when it finishes the store takes the whole set at once: the new skills in, the skill no longer listed out.
func TestApplyAgentSkillsUnfinishedRoundChangesNothing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	old := agentSkill("old", "ext.old", map[string]string{"SKILL.md": "# old\n"})
	a1 := agentSkill("alpha", "ext.a", map[string]string{"SKILL.md": "# alpha 1\n"})
	if need := applyAgentSkills(t, root, old, a1); len(need) != 0 {
		t.Fatalf("first set: need %v", need)
	}
	before := PluginPath(root)
	a2 := agentSkill("alpha", "ext.a", map[string]string{"SKILL.md": "# alpha 2\n"})
	beta := agentSkill("beta", "ext.b", map[string]string{"SKILL.md": "# beta\n"})

	// The round: digests (old is no longer listed), then alpha's files; beta's never come.
	if need := applyAgentSkills(t, root, digestOnly(a2), digestOnly(beta)); !slices.Equal(need, []string{"alpha", "beta"}) {
		t.Fatalf("digests: need %v", need)
	}
	if need := applyAgentSkills(t, root, a2, digestOnly(beta)); !slices.Equal(need, []string{"beta"}) {
		t.Fatalf("alpha's files: need %v", need)
	}
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"alpha", "old"}) {
		t.Fatalf("the store changed before the round finished: %v", got)
	}
	if err := WritePlugin(root); err != nil { // a hub connection meanwhile
		t.Fatal(err)
	}
	if got := PluginPath(root); got != before {
		t.Fatalf("a version built meanwhile is not the one before the round: %s, want %s", got, before)
	}
	if got := readString(t, filepath.Join(before, "skills", "alpha", "SKILL.md")); got != "# alpha 1\n" {
		t.Fatalf("the loaded version's alpha changed: %q", got)
	}

	// Tried again: alpha's files wait, so only beta is asked for; with them the round finishes.
	if need := applyAgentSkills(t, root, digestOnly(a2), digestOnly(beta)); !slices.Equal(need, []string{"beta"}) {
		t.Fatalf("tried again: need %v", need)
	}
	if need := applyAgentSkills(t, root, digestOnly(a2), beta); len(need) != 0 {
		t.Fatalf("beta's files: need %v", need)
	}
	if got := AgentSkillNames(root); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Fatalf("the finished round's set: %v", got)
	}
	after := PluginPath(root)
	if after == before || readString(t, filepath.Join(after, "skills", "alpha", "SKILL.md")) != "# alpha 2\n" {
		t.Fatalf("the new version holds the new alpha: %s", after)
	}
	if _, err := os.Lstat(filepath.Join(root, agentSkillsIncoming)); !os.IsNotExist(err) {
		t.Fatalf("nothing waits once the round finished: %v", err)
	}
}

// What waits from an earlier round goes when a set no longer lists it at that digest: the next round asks for the
// skill's files again rather than taking stale ones.
func TestApplyAgentSkillsDropsWhatNoLongerWaits(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	a1 := agentSkill("alpha", "ext.a", map[string]string{"SKILL.md": "# alpha 1\n"})
	beta := agentSkill("beta", "ext.b", map[string]string{"SKILL.md": "# beta\n"})
	if need := applyAgentSkills(t, root, a1, digestOnly(beta)); !slices.Equal(need, []string{"beta"}) {
		t.Fatalf("need %v", need)
	}
	a2 := agentSkill("alpha", "ext.a", map[string]string{"SKILL.md": "# alpha 2\n"})
	if need := applyAgentSkills(t, root, digestOnly(a2), digestOnly(beta)); !slices.Equal(need, []string{"alpha", "beta"}) {
		t.Fatalf("alpha changed since its files waited: need %v", need)
	}
	if _, err := os.Lstat(filepath.Join(root, agentSkillsIncoming, "alpha")); !os.IsNotExist(err) {
		t.Fatalf("the stale copy still waits: %v", err)
	}
}
