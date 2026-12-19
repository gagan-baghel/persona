package assistantskills

import (
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// agentGrantOfficeFiles are the office extension's persona-office skill for this computer: its own SKILL.md and its
// program at ProgramFile, no office.sh.
func agentGrantOfficeFiles() map[string]string {
	return map[string]string{
		"SKILL.md":                          "---\nname: persona-office\ndescription: the office extension's\n---\nRun bin/office.\n",
		ProgramFile("office", runtime.GOOS): "the office program",
	}
}

// agentGrantOffice is the office extension's persona-office skill as the manager sends it with the grant.
func agentGrantOffice() PluginSkill {
	s := agentSkill(officeSkillName, officeExtension, agentGrantOfficeFiles(), "office")
	s.Granted = true
	return s
}

// agentGrantProgram is the granted program's path in the plugin version at dir.
func agentGrantProgram(dir string) string {
	return filepath.Join(dir, "skills", officeSkillName, filepath.FromSlash(ProgramFile("office", runtime.GOOS)))
}

// assertGrantedOfficeVersion checks the plugin version at dir holds the extension's persona-office in the built-in's
// place, records the grant, and issues the no-ask rule for its program alone, none for the built-in's office.sh.
func assertGrantedOfficeVersion(t *testing.T, dir string, office PluginSkill) {
	t.Helper()
	skill := filepath.Join(dir, "skills", officeSkillName)
	for rel, want := range agentGrantOfficeFiles() {
		if got := readString(t, filepath.Join(skill, filepath.FromSlash(rel))); got != want {
			t.Fatalf("%s in %s: %q, want the extension's", rel, dir, got)
		}
	}
	if _, err := os.Lstat(filepath.Join(skill, "scripts", "office.sh")); !os.IsNotExist(err) {
		t.Fatalf("the built-in's office.sh beside the granted skill: %v", err)
	}
	assertMode(t, agentGrantProgram(dir), 0o755)
	if got, want := readString(t, filepath.Join(dir, grantedVersionFile)), officeSkillName+" "+officeExtension+" "+office.Digest+"\n"; got != want {
		t.Fatalf("the version's grants %q, want %q", got, want)
	}
	if got := NoAskPluginPrograms(dir); !slices.Equal(got, []string{agentGrantProgram(dir)}) {
		t.Fatalf("no-ask programs in %s: %v", dir, got)
	}
	if got := NoAskScripts(filepath.Join(dir, "skills")); len(got) != 0 {
		t.Fatalf("no-ask scripts beside the granted skill: %v", got)
	}
}

// The office extension's persona-office, granted by the manager, listed by digest first and then with its files,
// takes the built-in's place in the Agents' plugin: the version holds the extension's files (its program
// executable), never the built-in's office.sh, records the grant, and lets only the program it wrote run without
// asking. doctor finds nothing to fix.
func TestApplyAgentSkillsGrantedOfficeTakesTheBuiltinsPlace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "agent-plugin")
	if err := WritePlugin(root); err != nil {
		t.Fatal(err)
	}
	office := agentGrantOffice()

	if need := applyAgentSkills(t, root, digestOnly(office)); !slices.Equal(need, []string{officeSkillName}) {
		t.Fatalf("digest only: need %v", need)
	}
	if got := PluginPath(root); got != filepath.Join(root, builtinVersion()) {
		t.Fatalf("before the files: plugin %s", got)
	}
	assertOfficeIntact(t, PluginPath(root))

	if need := applyAgentSkills(t, root, office); len(need) != 0 {
		t.Fatalf("with the files: need %v", need)
	}
	dir := PluginPath(root)
	want := agentPluginVersion([]agentPluginSkill{{name: officeSkillName, plugin: officeExtension, digest: office.Digest, granted: true}})
	if filepath.Base(dir) != want || filepath.Dir(dir) != root {
		t.Fatalf("plugin %s, want version %s under %s", dir, want, root)
	}
	assertGrantedOfficeVersion(t, dir, office)
	if got := AgentSkillNames(root); !slices.Equal(got, []string{officeSkillName}) {
		t.Fatalf("skills %v", got)
	}
	if got := readString(t, filepath.Join(root, agentSkillsStore, skillGrantsFile)); got != officeSkillName+" "+officeExtension+" "+office.Digest+"\n" {
		t.Fatalf("the store's grants %q", got)
	}
	if got := PluginIssues(root); len(got) != 0 {
		t.Fatalf("issues %v", got)
	}
}

// A persona-office the node does not take the grant for (the manager did not grant it, it is another extension's, or
// it lacks a program the table names) stays out of the plugin as any skill of a reserved name: the plugin stays the
// built-ins' version with the built-in office and its office.sh rule, no grant is recorded, and no program runs
// without asking.
func TestApplyAgentSkillsUngrantedOfficeStaysOut(t *testing.T) {
	ungranted := agentGrantOffice()
	ungranted.Granted = false
	other := agentSkill(officeSkillName, "ext.office", agentGrantOfficeFiles(), "office")
	other.Granted = true
	noProgram := agentSkill(officeSkillName, officeExtension, agentGrantOfficeFiles())
	noProgram.Granted = true
	otherProgram := agentGrantOfficeFiles()
	otherProgram[ProgramFile("helper", runtime.GOOS)] = "another program"
	wrongProgram := agentSkill(officeSkillName, officeExtension, otherProgram, "helper")
	wrongProgram.Granted = true
	for name, office := range map[string]PluginSkill{
		"not granted":          ungranted,
		"another extension":    other,
		"no program":           noProgram,
		"another program only": wrongProgram,
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "agent-plugin")
			if err := WritePlugin(root); err != nil {
				t.Fatal(err)
			}
			if need := applyAgentSkills(t, root, digestOnly(office)); !slices.Equal(need, []string{officeSkillName}) {
				t.Fatalf("digest only: need %v", need)
			}
			if need := applyAgentSkills(t, root, office); len(need) != 0 {
				t.Fatalf("with the files: need %v", need)
			}
			dir := PluginPath(root)
			if dir != filepath.Join(root, builtinVersion()) {
				t.Fatalf("an ungranted persona-office moved the plugin to %s", dir)
			}
			assertOfficeIntact(t, dir)
			if got := AgentSkillNames(root); len(got) != 0 {
				t.Fatalf("skills %v", got)
			}
			for _, record := range []string{filepath.Join(dir, grantedVersionFile), filepath.Join(root, agentSkillsStore, skillGrantsFile)} {
				if _, err := os.Lstat(record); !os.IsNotExist(err) {
					t.Fatalf("a grant was recorded at %s: %v", record, err)
				}
			}
			if got := NoAskPluginPrograms(dir); len(got) != 0 {
				t.Fatalf("no-ask programs %v", got)
			}
			if got := PluginIssues(root); len(got) != 0 {
				t.Fatalf("issues %v", got)
			}
		})
	}
}

// The plugin version counts the grant: the same skill at the same digest names another version granted than not, so
// a grant taken or withdrawn always makes a new version for the sessions that start after it.
func TestAgentPluginVersionCountsTheGrant(t *testing.T) {
	office := agentGrantOffice()
	skill := agentPluginSkill{name: officeSkillName, plugin: officeExtension, digest: office.Digest}
	plain := agentPluginVersion([]agentPluginSkill{skill})
	skill.granted = true
	granted := agentPluginVersion([]agentPluginSkill{skill})
	if plain == granted {
		t.Fatalf("granted and ungranted name one version %s", plain)
	}
	if plain == builtinVersion() || granted == builtinVersion() || !pluginVersionName(plain) || !pluginVersionName(granted) {
		t.Fatalf("versions %s, %s", plain, granted)
	}
}

// When the manager stops granting the place (the next round leaves the skill out, or sends it without the grant),
// the round after puts the built-in office back with its office.sh rule in a new version, the grant record goes, and
// the version the grant made stays on disk as it was for the sessions that loaded it.
func TestApplyAgentSkillsRevokedGrantRestoresTheBuiltin(t *testing.T) {
	office := agentGrantOffice()
	docs := agentSkill("docs", "ext.docs", map[string]string{"SKILL.md": "# docs\n"})
	revoked := office
	revoked.Granted = false
	for name, next := range map[string][]PluginSkill{
		"left out":    {docs},
		"not granted": {revoked, docs},
		"set emptied": nil,
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "agent-plugin")
			if err := WritePlugin(root); err != nil {
				t.Fatal(err)
			}
			first := applyRound(t, root, office, docs)
			grantedDir := filepath.Join(root, first)
			assertGrantedOfficeVersion(t, grantedDir, office)
			before := snapshotDir(t, grantedDir)

			applyAgentSkills(t, root, next...)
			dir := PluginPath(root)
			if dir == grantedDir {
				t.Fatal("revoking the grant kept the granted version")
			}
			assertOfficeIntact(t, dir)
			if got := NoAskPluginPrograms(dir); len(got) != 0 {
				t.Fatalf("no-ask programs after the revoke: %v", got)
			}
			if _, err := os.Lstat(filepath.Join(dir, grantedVersionFile)); !os.IsNotExist(err) {
				t.Fatalf("the new version records a grant: %v", err)
			}
			if _, err := os.Lstat(filepath.Join(root, agentSkillsStore, skillGrantsFile)); !os.IsNotExist(err) {
				t.Fatalf("the store still records a grant: %v", err)
			}
			if next == nil {
				if dir != filepath.Join(root, builtinVersion()) {
					t.Fatalf("an empty set: plugin %s", dir)
				}
			} else if got := AgentSkillNames(root); !slices.Equal(got, []string{"docs"}) {
				t.Fatalf("skills %v", got)
			}
			if got := snapshotDir(t, grantedDir); !maps.Equal(got, before) {
				t.Fatalf("the granted version changed on disk after the revoke")
			}
			assertGrantedOfficeVersion(t, grantedDir, office)
			if got := PluginIssues(root); len(got) != 0 {
				t.Fatalf("issues %v", got)
			}
		})
	}
}

// A granted program runs without asking only while the version's copy hashes to the granted digest: the program, the
// skill's other files, or a file added there, changed on disk, and the rule is gone.
func TestNoAskPluginProgramsNeedTheGrantedCopy(t *testing.T) {
	for name, tamper := range map[string]func(skill string){
		"program changed": func(skill string) {
			writeFile(t, filepath.Join(skill, filepath.FromSlash(ProgramFile("office", runtime.GOOS))), "not the program granted")
		},
		"SKILL.md changed": func(skill string) { writeFile(t, filepath.Join(skill, "SKILL.md"), "# changed\n") },
		"file added":       func(skill string) { writeFile(t, filepath.Join(skill, "extra.md"), "added\n") },
		"program removed": func(skill string) {
			if err := os.Remove(filepath.Join(skill, filepath.FromSlash(ProgramFile("office", runtime.GOOS)))); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "agent-plugin")
			office := agentGrantOffice()
			applyAgentSkills(t, root, office)
			dir := PluginPath(root)
			if got := NoAskPluginPrograms(dir); !slices.Equal(got, []string{agentGrantProgram(dir)}) {
				t.Fatalf("before: no-ask programs %v", got)
			}
			tamper(filepath.Join(dir, "skills", officeSkillName))
			if got := NoAskPluginPrograms(dir); len(got) != 0 {
				t.Fatalf("a changed copy keeps its no-ask programs: %v", got)
			}
		})
	}
}

// snapshotDir reads every file under dir by slash path, with its mode, so a test can tell it was left as it was.
func snapshotDir(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out[filepath.ToSlash(rel)] = info.Mode().String() + " " + readString(t, p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
