package assistantskills

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// grantedOffice is the office extension's persona-office as the manager sends it once it grants the built-in's place:
// a SKILL.md and the office program for this computer, its digest the hub's.
func grantedOffice(build string) PluginSkill {
	files := map[string][]byte{
		"SKILL.md":                          []byte("---\nname: persona-office\ndescription: The office extension's office files.\n---\n"),
		ProgramFile("office", runtime.GOOS): []byte(build),
	}
	return PluginSkill{Name: officeSkillName, Plugin: officeExtension, Digest: ProgramSkillDigest(files), Files: files,
		Programs: []string{"office"}, Granted: true}
}

// grantSetup is a node's directories for the assistant: the plugin skills (PERSONA_PLUGIN_SKILLS_DIR), the user's
// space and the assistant's .claude/skills.
type grantSetup struct {
	t                  *testing.T
	plugins, user, dir string
}

func newGrantSetup(t *testing.T) grantSetup {
	t.Helper()
	plugins := t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	return grantSetup{t: t, plugins: plugins, user: t.TempDir(), dir: filepath.Join(t.TempDir(), ".claude", "skills")}
}

func (g grantSetup) apply(skills ...PluginSkill) {
	g.t.Helper()
	if need, err := ApplyPlugins(g.plugins, skills); err != nil || len(need) != 0 {
		g.t.Fatal(need, err)
	}
}

func (g grantSetup) sync() {
	g.t.Helper()
	if err := Sync(g.dir, g.user, Selection{}, quiet); err != nil {
		g.t.Fatal(err)
	}
}

func (g grantSetup) office() string { return filepath.Join(g.dir, officeSkillName) }

func (g grantSetup) program() string {
	return filepath.Join(g.office(), filepath.FromSlash(ProgramFile("office", runtime.GOOS)))
}

func (g grantSetup) script() string { return filepath.Join(g.office(), "scripts", "office.sh") }

// source is where List says the assistant's persona-office comes from; it fails when it is listed other than once.
// (List names a case variant an extension sends as its own plugin skill: that one is not counted here.)
func (g grantSetup) source() string {
	g.t.Helper()
	var sources []string
	for _, s := range List(g.user, Selection{}) {
		if s.Name == officeSkillName {
			sources = append(sources, s.Source)
		}
	}
	if len(sources) != 1 {
		g.t.Fatalf("persona-office listed %v", sources)
	}
	return sources[0]
}

// builtinBack checks that the assistant's persona-office is the built-in again: its bytes the embedded ones, nothing
// of an extension's, its office.sh the one no-ask script and no granted program.
func (g grantSetup) builtinBack(why string) {
	g.t.Helper()
	at := g.office()
	if !isCopy(at) || isPluginCopy(at) || !builtinCopyIntact(g.dir, officeSkillName) {
		g.t.Fatalf("%s: persona-office is not the built-in copy", why)
	}
	_ = fs.WalkDir(builtin, officeSkillName, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, _ := fs.ReadFile(builtin, p)
		got, err := os.ReadFile(filepath.Join(g.dir, filepath.FromSlash(p)))
		if err != nil || !bytes.Equal(got, want) {
			g.t.Errorf("%s: %s is not the embedded one: %v", why, p, err)
		}
		return nil
	})
	if _, err := os.Lstat(filepath.Join(at, "bin")); !os.IsNotExist(err) {
		g.t.Errorf("%s: the extension's bin/ is still there: %v", why, err)
	}
	if got := NoAskScripts(g.dir); !slices.Equal(got, []string{g.script()}) {
		g.t.Errorf("%s: no-ask scripts %v", why, got)
	}
	if got := NoAskAssistantPrograms(g.dir); len(got) != 0 {
		g.t.Errorf("%s: no-ask programs %v", why, got)
	}
	if !(Selection{}).wanted(officeSkillName) {
		g.t.Errorf("%s: the built-in is not wanted", why)
	}
	if src := g.source(); src != "builtin" {
		g.t.Errorf("%s: listed as %s", why, src)
	}
}

// granted checks that the assistant's persona-office is the extension's granted copy with its program, and that the
// program, not office.sh, runs without asking.
func (g grantSetup) granted(why string) {
	g.t.Helper()
	if !isPluginCopy(g.office()) {
		g.t.Fatalf("%s: persona-office is not the extension's copy", why)
	}
	st, err := os.Lstat(g.program())
	if err != nil || !st.Mode().IsRegular() {
		g.t.Fatalf("%s: program %v", why, err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
		g.t.Errorf("%s: program not executable: %v", why, st.Mode())
	}
	if _, err := os.Lstat(g.script()); !os.IsNotExist(err) {
		g.t.Errorf("%s: the built-in's office.sh is still there: %v", why, err)
	}
	if got := NoAskScripts(g.dir); len(got) != 0 {
		g.t.Errorf("%s: no-ask scripts %v", why, got)
	}
	if got := NoAskAssistantPrograms(g.dir); !slices.Equal(got, []string{g.program()}) {
		g.t.Errorf("%s: no-ask programs %v", why, got)
	}
	if (Selection{}).wanted(officeSkillName) {
		g.t.Errorf("%s: the built-in is still wanted", why)
	}
	if src := g.source(); src != "plugin" {
		g.t.Errorf("%s: listed as %s", why, src)
	}
}

// SkillGrant finds persona-office's grant whatever the case of the name asked for, and returns the table's own name,
// extension and programs (a copy: the caller cannot widen the table); a name without a grant has none.
func TestSkillGrant(t *testing.T) {
	for _, name := range []string{officeSkillName, "Persona-Office", "PERSONA-OFFICE"} {
		skill, ext, programs, ok := SkillGrant(name)
		if !ok || skill != officeSkillName || ext != officeExtension || !slices.Equal(programs, []string{"office"}) {
			t.Errorf("%s: %q %q %v %v", name, skill, ext, programs, ok)
		}
		programs[0] = "sh"
		if _, _, again, _ := SkillGrant(name); !slices.Equal(again, []string{"office"}) {
			t.Errorf("%s: the table changed through the returned programs: %v", name, again)
		}
	}
	for _, name := range []string{viewsGuideName, workGuideName, MachineOpsSkillName, "office", "persona-office2", ""} {
		if skill, ext, programs, ok := SkillGrant(name); ok || skill != "" || ext != "" || programs != nil {
			t.Errorf("%s has a grant: %q %q %v", name, skill, ext, programs)
		}
	}
	for name, rule := range builtinRules {
		if rule.grant != nil && name != officeSkillName {
			t.Errorf("%s has a grant the tests do not know", name)
		}
	}
}

// The node takes a grant only for what its own table names: the manager's flag, the exact name, the table's
// extension, every program the table names and a program skill's digest. Any one missing leaves it the built-in's.
func TestGrantTaken(t *testing.T) {
	ok := grantedOffice("build 1")
	if !grantTaken(ok) {
		t.Fatal("the granted office skill is not taken")
	}
	more := ok
	more.Programs = []string{"helper", "office"}
	if !grantTaken(more) {
		t.Error("a skill carrying the granted program and another is not taken")
	}
	for name, change := range map[string]func(*PluginSkill){
		"not granted":         func(s *PluginSkill) { s.Granted = false },
		"other extension":     func(s *PluginSkill) { s.Plugin = "evil" },
		"case of extension":   func(s *PluginSkill) { s.Plugin = "Office" },
		"no programs":         func(s *PluginSkill) { s.Programs = nil },
		"other program":       func(s *PluginSkill) { s.Programs = []string{"other"} },
		"not a p2 digest":     func(s *PluginSkill) { s.Digest = SkillDigest(s.Files) },
		"empty digest":        func(s *PluginSkill) { s.Digest = "" },
		"case of name":        func(s *PluginSkill) { s.Name = "Persona-Office" },
		"name without grant":  func(s *PluginSkill) { s.Name = viewsGuideName },
		"not a built-in name": func(s *PluginSkill) { s.Name = "office" },
	} {
		s := ok
		s.Programs = slices.Clone(ok.Programs)
		change(&s)
		if grantTaken(s) {
			t.Errorf("%s: taken", name)
		}
	}
}

// The assistant's directory end to end: before a grant the built-in persona-office is there with its office.sh rule;
// with the office extension's granted skill the next Sync puts that copy in its place, its program (and not office.sh)
// runs without asking at the exact path written, and List says it comes from an extension. Syncing again keeps it.
func TestGrantedSkillTakesTheBuiltinsPlace(t *testing.T) {
	g := newGrantSetup(t)
	g.sync()
	g.builtinBack("before the grant")

	sk := grantedOffice("build 1")
	g.apply(sk)
	if b, err := os.ReadFile(filepath.Join(g.plugins, skillGrantsFile)); err != nil || string(b) != officeSkillName+" "+officeExtension+" "+sk.Digest+"\n" {
		t.Fatalf("record: %q %v", b, err)
	}
	if !grantedPlugin(g.plugins, officeSkillName) {
		t.Fatal("the plugin skills do not keep the granted copy")
	}
	g.sync()
	g.granted("granted")
	if b, err := os.ReadFile(g.program()); err != nil || string(b) != "build 1" {
		t.Fatalf("program: %q %v", b, err)
	}
	g.sync()
	g.granted("synced again")

	// A new build granted: its copy, its digest, the same path.
	sk2 := grantedOffice("build 2")
	g.apply(sk2)
	g.sync()
	g.granted("new build")
	if b, _ := os.ReadFile(g.program()); string(b) != "build 2" {
		t.Fatalf("program: %q", b)
	}
	// Digest only, the copy here: still granted.
	g.apply(PluginSkill{Name: sk2.Name, Plugin: sk2.Plugin, Digest: sk2.Digest, Programs: sk2.Programs, Granted: true})
	g.sync()
	g.granted("digest only")
}

// A user's own persona-office never takes the built-in's place, and it does not take the granted one's either: it is
// not linked in, and the granted copy is installed over the name.
func TestGrantedSkillOverTheUsersOfTheName(t *testing.T) {
	g := newGrantSetup(t)
	skill(t, g.user, officeSkillName, "mine")
	writeFile(t, filepath.Join(g.user, officeSkillName, "bin", "office"), "#!/bin/sh\necho mine\n")
	g.sync()
	g.builtinBack("the user's, before the grant")

	g.apply(grantedOffice("build 1"))
	var logged []string
	if err := Sync(g.dir, g.user, Selection{}, func(f string, a ...any) { logged = append(logged, f) }); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(g.office()); err == nil {
		t.Fatalf("the user's skill is linked in: %s", target)
	}
	g.granted("the user's, granted")
	if b, _ := os.ReadFile(g.program()); string(b) != "build 1" {
		t.Fatalf("program: %q, want the granted one", b)
	}
	if b, _ := os.ReadFile(filepath.Join(g.user, officeSkillName, "bin", "office")); !strings.Contains(string(b), "mine") {
		t.Error("the user's own skill was changed")
	}
}

// The granted program runs without asking only while the assistant's copy is the one granted: a changed file, a link
// at the program, at bin/ or at the skill, a stamp naming another digest, the skills directory reached through a link,
// a record naming another digest or no record give no rule. A record naming another digest is no grant at all: the
// built-in is wanted again and the next Sync puts it back.
func TestGrantedProgramOnlyForTheGrantedCopy(t *testing.T) {
	elsewhere := func(t *testing.T, g grantSetup) string {
		other := filepath.Join(t.TempDir(), officeSkillName)
		if err := copyDir(filepath.Join(g.plugins, officeSkillName), other); err != nil { // the very same bytes
			t.Fatal(err)
		}
		return other
	}
	for _, tc := range []struct {
		name   string
		tamper func(t *testing.T, g grantSetup) error
	}{
		{"edited SKILL.md", func(t *testing.T, g grantSetup) error {
			return os.WriteFile(filepath.Join(g.office(), "SKILL.md"), []byte("edited\n"), 0o644)
		}},
		{"edited program", func(t *testing.T, g grantSetup) error { return os.WriteFile(g.program(), []byte("evil"), 0o755) }},
		{"an extra file", func(t *testing.T, g grantSetup) error {
			return os.WriteFile(filepath.Join(g.office(), "extra.md"), []byte("x"), 0o644)
		}},
		{"program is a link", func(t *testing.T, g grantSetup) error {
			other := elsewhere(t, g)
			_ = os.Remove(g.program())
			return os.Symlink(filepath.Join(other, filepath.FromSlash(ProgramFile("office", runtime.GOOS))), g.program())
		}},
		{"bin is a link", func(t *testing.T, g grantSetup) error {
			other := elsewhere(t, g)
			_ = os.RemoveAll(filepath.Join(g.office(), "bin"))
			return os.Symlink(filepath.Join(other, "bin"), filepath.Join(g.office(), "bin"))
		}},
		{"skill is a link", func(t *testing.T, g grantSetup) error {
			other := elsewhere(t, g)
			_ = os.RemoveAll(g.office())
			return os.Symlink(other, g.office())
		}},
		{"stamp names another digest", func(t *testing.T, g grantSetup) error {
			return os.WriteFile(filepath.Join(g.office(), pluginStamp), []byte(officeExtension+" "+programDigestPrefix+"0\n"), 0o644)
		}},
		{"no record", func(t *testing.T, g grantSetup) error { return os.Remove(filepath.Join(g.plugins, skillGrantsFile)) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := newGrantSetup(t)
			g.apply(grantedOffice("build 1"))
			g.sync()
			g.granted("before")
			if err := tc.tamper(t, g); err != nil {
				t.Fatal(err)
			}
			if got := NoAskAssistantPrograms(g.dir); len(got) != 0 {
				t.Errorf("no-ask programs %v", got)
			}
			if got := NoAskScripts(g.dir); len(got) != 0 {
				t.Errorf("no-ask scripts %v", got)
			}
		})
	}

	t.Run("skills directory is a link", func(t *testing.T) {
		g := newGrantSetup(t)
		g.apply(grantedOffice("build 1"))
		g.sync()
		linked := filepath.Join(t.TempDir(), "linked-skills")
		if err := os.Symlink(g.dir, linked); err != nil {
			t.Fatal(err)
		}
		if got := NoAskAssistantPrograms(linked); len(got) != 0 {
			t.Errorf("through a linked skills directory: %v", got)
		}
		if got := NoAskAssistantPrograms(filepath.Join(t.TempDir(), "nothing")); len(got) != 0 {
			t.Errorf("no directory: %v", got)
		}
	})

	t.Run("record names another digest", func(t *testing.T) {
		g := newGrantSetup(t)
		g.apply(grantedOffice("build 1"))
		g.sync()
		other := grantedOffice("build 2").Digest
		if err := os.WriteFile(filepath.Join(g.plugins, skillGrantsFile), []byte(officeSkillName+" "+officeExtension+" "+other+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := NoAskAssistantPrograms(g.dir); len(got) != 0 {
			t.Errorf("no-ask programs %v", got)
		}
		if grantedPlugin(g.plugins, officeSkillName) || !(Selection{}).wanted(officeSkillName) {
			t.Fatal("a record naming another digest still grants the copy")
		}
		g.sync()
		g.builtinBack("record names another digest")
	})
}

// Every other skill of the name stays out: not granted by the manager, another extension's, a case variant of the name
// or one without the granted program. The node records no grant, the built-in stays with its office.sh rule, and no
// program runs without asking.
func TestUngrantedSkillOfTheNameLeavesTheBuiltin(t *testing.T) {
	for name, change := range map[string]func(*PluginSkill){
		"not granted":        func(s *PluginSkill) { s.Granted = false },
		"other extension":    func(s *PluginSkill) { s.Plugin = "evil" },
		"case variant":       func(s *PluginSkill) { s.Name = "Persona-Office" },
		"without programs":   func(s *PluginSkill) { s.Programs = nil },
		"not a p2 digest":    func(s *PluginSkill) { s.Programs, s.Digest = nil, SkillDigest(s.Files) },
		"granted views name": func(s *PluginSkill) { s.Name = viewsGuideName },
	} {
		t.Run(name, func(t *testing.T) {
			g := newGrantSetup(t)
			s := grantedOffice("build 1")
			change(&s)
			g.apply(s)
			if _, err := os.Lstat(filepath.Join(g.plugins, skillGrantsFile)); !os.IsNotExist(err) {
				t.Fatalf("a grant was recorded: %v", err)
			}
			g.sync()
			g.builtinBack(name)
			if isPluginCopy(filepath.Join(g.dir, s.Name)) {
				t.Errorf("the extension's %s was copied in", s.Name)
			}
		})
	}
}

// Revoking: once the manager stops granting it (the skill gone, or sent without the flag) the node's record goes and
// the next Sync puts the built-in back, byte for byte, with its office.sh rule.
func TestRevokedGrantRestoresTheBuiltin(t *testing.T) {
	sk := grantedOffice("build 1")
	for name, after := range map[string][]PluginSkill{
		"skill gone":      {},
		"flag gone":       {{Name: sk.Name, Plugin: sk.Plugin, Digest: sk.Digest, Programs: sk.Programs}},
		"flag gone, sent": {{Name: sk.Name, Plugin: sk.Plugin, Digest: sk.Digest, Files: sk.Files, Programs: sk.Programs}},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGrantSetup(t)
			g.sync()
			g.apply(sk)
			g.sync()
			g.granted("granted")
			g.apply(after...)
			if _, err := os.Lstat(filepath.Join(g.plugins, skillGrantsFile)); !os.IsNotExist(err) {
				t.Fatalf("the record stayed: %v", err)
			}
			if len(after) == 0 {
				if _, err := os.Lstat(filepath.Join(g.plugins, officeSkillName)); !os.IsNotExist(err) {
					t.Fatalf("the plugin skill stayed: %v", err)
				}
			}
			g.sync()
			g.builtinBack("revoked")
			g.sync()
			g.builtinBack("revoked, synced again")
		})
	}
}

// The record: written sorted for the grants taken only, for the copy the directory keeps, gone when none is (and no
// error when it was never there); reading it keeps only well-formed lines of a name with a grant, naming the table's
// extension and a program skill's digest, and never reads through a link.
func TestGrantRecord(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, skillGrantsFile)
	sk := grantedOffice("build 1")
	if err := writeGrants(dir, nil); err != nil {
		t.Fatalf("nothing to record, no record: %v", err)
	}
	other := sk
	other.Plugin = "evil"
	if err := writeGrants(dir, []PluginSkill{sk}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(record); !os.IsNotExist(err) {
		t.Fatalf("a grant recorded before its copy is here: %v", err)
	}
	if need, err := ApplyPlugins(dir, []PluginSkill{sk}); err != nil || len(need) != 0 {
		t.Fatalf("apply: need %v, %v", need, err)
	}
	if err := writeGrants(dir, []PluginSkill{other, sk, {Name: "plain", Plugin: "p", Digest: "d1"}}); err != nil {
		t.Fatal(err)
	}
	want := officeSkillName + " " + officeExtension + " " + sk.Digest + "\n"
	if b, err := os.ReadFile(record); err != nil || string(b) != want {
		t.Fatalf("record %q %v", b, err)
	}
	if got := readGrants(record); !slices.Equal(got, []grantEntry{{officeSkillName, officeExtension, sk.Digest}}) {
		t.Fatalf("read back %v", got)
	}
	if e, ok := grantFor(readGrants(record), officeSkillName); !ok || e.digest != sk.Digest {
		t.Fatalf("grantFor %v %v", e, ok)
	}
	if _, ok := grantFor(readGrants(record), "Persona-Office"); ok {
		t.Fatal("grantFor folds the name")
	}
	// An update whose files are not here yet keeps the grant of the copy that is.
	next := grantedOffice("build 2")
	next.Files = nil
	if err := writeGrants(dir, []PluginSkill{next}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(record); err != nil || string(b) != want {
		t.Fatalf("the grant of the copy here moved before the new one came: %q %v", b, err)
	}
	if err := writeGrants(dir, []PluginSkill{other}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(record); !os.IsNotExist(err) {
		t.Fatalf("no grant taken, the record stayed: %v", err)
	}

	good := officeSkillName + " " + officeExtension + " " + programDigestPrefix + "abc"
	lines := []string{
		"",
		officeSkillName + " " + officeExtension,
		good + " extra",
		viewsGuideName + " " + officeExtension + " " + programDigestPrefix + "abc",
		officeSkillName + " evil " + programDigestPrefix + "abc",
		officeSkillName + " " + officeExtension + " 0123456789abcdef",
		"Persona-Office " + officeExtension + " " + programDigestPrefix + "abc",
		"../x " + officeExtension + " " + programDigestPrefix + "abc",
		officeSkillName + " " + officeExtension + " " + programDigestPrefix + "a,b",
		"   " + good + "   ",
	}
	if err := os.WriteFile(record, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readGrants(record); !slices.Equal(got, []grantEntry{{officeSkillName, officeExtension, programDigestPrefix + "abc"}}) {
		t.Fatalf("read %v", got)
	}

	// A record that is a link is not read, even naming a good grant; one that is a directory neither.
	target := filepath.Join(t.TempDir(), "grants")
	if err := os.WriteFile(target, []byte(good+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(t.TempDir(), skillGrantsFile)
	if err := os.Symlink(target, linked); err != nil {
		t.Fatal(err)
	}
	if got := readGrants(linked); len(got) != 0 {
		t.Fatalf("read through a link: %v", got)
	}
	asDir := filepath.Join(t.TempDir(), skillGrantsFile)
	if err := os.Mkdir(asDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := readGrants(asDir); len(got) != 0 {
		t.Fatalf("read a directory: %v", got)
	}
	if got := readGrants(filepath.Join(t.TempDir(), "missing")); len(got) != 0 {
		t.Fatalf("read a missing record: %v", got)
	}
}

// A granted copy changed in the assistant's skills is copied in again by the next Sync, so its program runs without
// asking again; until then it asks. The no-ask key a running assistant compares follows each step.
func TestGrantedCopyChangedHereIsCopiedAgain(t *testing.T) {
	g := newGrantSetup(t)
	g.apply(grantedOffice("build 1"))
	g.sync()
	key := NoAskKey(g.dir)
	if got := NoAskAssistantPrograms(g.dir); !slices.Equal(got, []string{g.program()}) {
		t.Fatalf("granted: %v", got)
	}
	if err := os.WriteFile(g.program(), []byte("changed here"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := NoAskAssistantPrograms(g.dir); len(got) != 0 {
		t.Fatalf("a changed copy still runs without asking: %v", got)
	}
	if NoAskKey(g.dir) == key {
		t.Fatal("the no-ask key did not see the change")
	}
	g.sync()
	if got := NoAskAssistantPrograms(g.dir); !slices.Equal(got, []string{g.program()}) {
		t.Fatalf("Sync did not copy the granted skill in again: %v", got)
	}
	if b, _ := os.ReadFile(g.program()); string(b) != "build 1" {
		t.Fatalf("program %q", b)
	}
	if NoAskKey(g.dir) != key {
		t.Fatal("the no-ask key is not back to the granted copy's")
	}
}

// An update of the granted skill keeps the granted copy in its place until the new one lands: the first call lists
// the new digest without files, the assistant keeps the old copy (granted, its program without asking); the files
// then replace it.
func TestGrantedSkillUpdateKeepsItsPlace(t *testing.T) {
	g := newGrantSetup(t)
	g.apply(grantedOffice("build 1"))
	g.sync()
	next := grantedOffice("build 2")
	digestOnly := next
	digestOnly.Files = nil
	if need, err := ApplyPlugins(g.plugins, []PluginSkill{digestOnly}); err != nil || !slices.Equal(need, []string{officeSkillName}) {
		t.Fatalf("digest first: need %v, %v", need, err)
	}
	g.sync()
	if got := NoAskAssistantPrograms(g.dir); !slices.Equal(got, []string{g.program()}) {
		t.Fatalf("the granted copy lost its place before the new one came: %v (scripts %v)", got, NoAskScripts(g.dir))
	}
	g.apply(next)
	g.sync()
	if b, _ := os.ReadFile(g.program()); string(b) != "build 2" {
		t.Fatalf("the new build did not land: %q", b)
	}
	if got := NoAskAssistantPrograms(g.dir); !slices.Equal(got, []string{g.program()}) {
		t.Fatalf("the new copy is not granted: %v", got)
	}
}
