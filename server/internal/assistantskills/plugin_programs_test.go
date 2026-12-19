package assistantskills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// programSkill is a plugin skill carrying program docs for this computer, its digest the hub's.
func programSkill(name string, build string) PluginSkill {
	files := map[string][]byte{"SKILL.md": []byte("# " + name + "\n"), ProgramFile("docs", runtime.GOOS): []byte(build)}
	return PluginSkill{Name: name, Plugin: "docs", Digest: ProgramSkillDigest(files), Files: files, Programs: []string{"docs"}}
}

// A skill with programs is kept with its program executable at bin/<name>, the rest not; files that do not hash to
// its digest or lack a program leave the copy here as it was and do not stop the other skills; one the node has is
// asked for again only when its digest changed.
func TestPluginSkillPrograms(t *testing.T) {
	dir := t.TempDir()
	v1 := programSkill("docs", "build 1")
	plain := PluginSkill{Name: "plain", Plugin: "p", Digest: "d1", Files: map[string][]byte{"SKILL.md": []byte("plain\n")}}
	if need, err := ApplyPlugins(dir, []PluginSkill{v1, plain}); err != nil || len(need) != 0 {
		t.Fatal(need, err)
	}
	prog := filepath.Join(dir, "docs", filepath.FromSlash(ProgramFile("docs", runtime.GOOS)))
	if b, err := os.ReadFile(prog); err != nil || string(b) != "build 1" {
		t.Fatal(string(b), err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(prog); st.Mode().Perm() != 0o755 {
			t.Fatalf("program: %v, want 0755", st.Mode().Perm())
		}
		if st, _ := os.Stat(filepath.Join(dir, "docs", "SKILL.md")); st.Mode().Perm() != 0o644 {
			t.Fatalf("SKILL.md: %v, want 0644", st.Mode().Perm())
		}
	}

	// Digest only: kept while it is the one here, asked for when it changed.
	if need, err := ApplyPlugins(dir, []PluginSkill{{Name: "docs", Plugin: "docs", Digest: v1.Digest, Programs: []string{"docs"}}, plain}); err != nil || len(need) != 0 {
		t.Fatal(need, err)
	}
	v2 := programSkill("docs", "build 2")
	if need, _ := ApplyPlugins(dir, []PluginSkill{{Name: "docs", Plugin: "docs", Digest: v2.Digest, Programs: []string{"docs"}}, plain}); !slices.Equal(need, []string{"docs"}) {
		t.Fatal("a new digest is asked for:", need)
	}

	// Bytes changed on the way: not kept, v1 stays, the other skill still updates.
	tampered := v2
	tampered.Files = map[string][]byte{"SKILL.md": v2.Files["SKILL.md"], ProgramFile("docs", runtime.GOOS): []byte("evil")}
	plain2 := PluginSkill{Name: "plain", Plugin: "p", Digest: "d2", Files: map[string][]byte{"SKILL.md": []byte("plain 2\n")}}
	need, err := ApplyPlugins(dir, []PluginSkill{tampered, plain2})
	if err == nil || !strings.Contains(err.Error(), "not its digest") || len(need) != 0 {
		t.Fatal("a digest that does not check is reported:", need, err)
	}
	if b, _ := os.ReadFile(prog); string(b) != "build 1" {
		t.Fatalf("the copy here stays as it was: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "plain", "SKILL.md")); string(b) != "plain 2\n" {
		t.Fatalf("the other skill is applied all the same: %q", b)
	}

	// A program missing from the files, even with a digest that checks.
	missing := PluginSkill{Name: "docs", Plugin: "docs", Files: map[string][]byte{"SKILL.md": []byte("# docs\n")}, Programs: []string{"docs"}}
	missing.Digest = ProgramSkillDigest(missing.Files)
	if _, err := ApplyPlugins(dir, []PluginSkill{missing, plain2}); err == nil || !strings.Contains(err.Error(), "is not at") {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(prog); string(b) != "build 1" {
		t.Fatal("still the copy here")
	}

	// v2 checks: it replaces v1.
	if need, err := ApplyPlugins(dir, []PluginSkill{v2, plain2}); err != nil || len(need) != 0 {
		t.Fatal(need, err)
	}
	if b, _ := os.ReadFile(prog); string(b) != "build 2" {
		t.Fatalf("%q", b)
	}

	// Names the manifest does not allow stop the whole message before anything changes.
	for _, programs := range [][]string{{"a", "b", "c"}, {"../x"}, {"con"}, {"Docs"}, {""}} {
		bad := v1
		bad.Programs = programs
		if _, err := ApplyPlugins(dir, []PluginSkill{bad, {Name: "plain", Plugin: "p", Digest: "d3", Files: map[string][]byte{"SKILL.md": []byte("plain 3\n")}}}); err == nil {
			t.Errorf("%v: applied", programs)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "plain", "SKILL.md")); string(b) != "plain 2\n" {
		t.Fatalf("nothing changed: %q", b)
	}
}

// Windows keeps a program at bin/<name>.exe, every other system at bin/<name>.
func TestPluginSkillProgramFile(t *testing.T) {
	files := map[string][]byte{"SKILL.md": []byte("x"), "bin/docs.exe": []byte("MZ")}
	s := PluginSkill{Name: "docs", Plugin: "docs", Digest: ProgramSkillDigest(files), Files: files, Programs: []string{"docs"}}
	if err := checkProgramFiles(s, "windows", false); err != nil {
		t.Fatal(err)
	}
	if err := checkProgramFiles(s, "linux", false); err == nil {
		t.Fatal("linux looks for bin/docs")
	}
}

// A skill without programs goes over the wire as before (no programs field), and its digest is not checked: the
// hub's and node's behaviour for every extension without programs is unchanged.
func TestPluginSkillWithoutProgramsUnchanged(t *testing.T) {
	b, _ := json.Marshal(PluginSkill{Name: "plain", Plugin: "p", Digest: "d1", Files: map[string][]byte{"SKILL.md": []byte("x")}})
	if strings.Contains(string(b), "programs") {
		t.Fatal(string(b))
	}
	if need, err := ApplyPlugins(t.TempDir(), []PluginSkill{{Name: "plain", Plugin: "p", Digest: "not-a-hash", Files: map[string][]byte{"SKILL.md": []byte("x")}}}); err != nil || len(need) != 0 {
		t.Fatal(need, err)
	}
}

// The digests are the ones the hub computes. A skill without programs keeps the one every hub and node before had
// (names and contents in name order, a NUL after each name); a skill with programs has its own, pinned here, computed
// independently: "p2-" and SHA-256 over the domain line, then 8-byte big-endian counts and lengths.
func TestSkillDigestPinned(t *testing.T) {
	// sha256("a\x001b\x002"), the first 16 hex digits: unchanged since before #16265.
	if got := SkillDigest(map[string][]byte{"b": []byte("2"), "a": []byte("1")}); got != "0e11826e1bf49d46" {
		t.Fatal(got)
	}
	if got := ProgramSkillDigest(map[string][]byte{"b": []byte("2"), "a": []byte("1")}); got != "p2-5398a3bfaafd8975e3c5b1a1b9c28dc303f6a012da4958a4d45bd3ee87dd2c80" {
		t.Fatal(got)
	}
}

// Regression for the review of #19493: the old digest leaves the boundary between a file's contents and the next
// file's name unmarked, so a program can swallow the next file. Both sets below share SkillDigest 44c3f97fea318303;
// their ProgramSkillDigests differ, and the node keeps neither the changed program nor anything else of it.
func TestProgramSkillDigestHasNoBoundaryAmbiguity(t *testing.T) {
	prog := ProgramFile("docs", runtime.GOOS)
	trusted := map[string][]byte{"SKILL.md": []byte("# docs\n"), prog: []byte("trusted"), "z": []byte("tail")}
	changed := map[string][]byte{"SKILL.md": []byte("# docs\n"), prog: []byte("trustedz\x00tail")}
	if runtime.GOOS != "windows" {
		if a, b := SkillDigest(trusted), SkillDigest(changed); a != "44c3f97fea318303" || b != a {
			t.Fatalf("the reviewed sets: SkillDigest %s and %s, want both 44c3f97fea318303", a, b)
		}
		if got := ProgramSkillDigest(trusted); got != "p2-5b6f426399454fbd9380bcd2c7bc63263fc97028a00d3920e055dfcdf0399e39" {
			t.Fatal(got)
		}
		if got := ProgramSkillDigest(changed); got != "p2-a161843a9d6470eea68ebad4f8f5e5a42dcf5a744ef6d43e71e54f6dd18fc69b" {
			t.Fatal(got)
		}
	}
	if ProgramSkillDigest(trusted) == ProgramSkillDigest(changed) {
		t.Fatal("two different sets of files share a program skill's digest")
	}

	dir := t.TempDir()
	at := filepath.Join(dir, "docs", filepath.FromSlash(prog))
	// The trusted digest with the changed files: refused, nothing written.
	_, err := ApplyPlugins(dir, []PluginSkill{{Name: "docs", Plugin: "docs", Digest: ProgramSkillDigest(trusted), Files: changed, Programs: []string{"docs"}}})
	if err == nil || !strings.Contains(err.Error(), "not its digest") {
		t.Fatalf("changed program accepted: %v", err)
	}
	if _, err := os.Stat(at); !os.IsNotExist(err) {
		t.Fatalf("a program was written: %v", err)
	}
	// The trusted files are kept; the changed ones under the trusted digest leave them as they are.
	if _, err := ApplyPlugins(dir, []PluginSkill{{Name: "docs", Plugin: "docs", Digest: ProgramSkillDigest(trusted), Files: trusted, Programs: []string{"docs"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyPlugins(dir, []PluginSkill{{Name: "docs", Plugin: "docs", Digest: ProgramSkillDigest(trusted), Files: changed, Programs: []string{"docs"}}}); err == nil {
		t.Fatal("changed program accepted over the trusted one")
	}
	if b, _ := os.ReadFile(at); string(b) != "trusted" {
		t.Fatalf("program here: %q, want the trusted one", b)
	}
	// The old digest cannot vouch for a skill with programs, even when it matches its files.
	if _, err := ApplyPlugins(dir, []PluginSkill{{Name: "docs", Plugin: "docs", Digest: SkillDigest(changed), Files: changed, Programs: []string{"docs"}}}); err == nil || !strings.Contains(err.Error(), "is not a program skill's") {
		t.Fatalf("a SkillDigest was taken for a skill with programs: %v", err)
	}
	if b, _ := os.ReadFile(at); string(b) != "trusted" {
		t.Fatalf("program here: %q, want the trusted one", b)
	}
}

func TestWriteFileModeEnforcesExplicitPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix mode bits")
	}
	dir := t.TempDir()
	execPath := filepath.Join(dir, "tool")
	dataPath := filepath.Join(dir, "SKILL.md")
	// Pre-create with restrictive 0600 to verify writeFileMode updates existing modes as well as new files.
	if err := os.WriteFile(execPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeFileMode(execPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFileMode(dataPath, []byte("# skill\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(execPath); err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("execPath mode = %v (err %v), want 0755", st, err)
	}
	if st, err := os.Stat(dataPath); err != nil || st.Mode().Perm() != 0o644 {
		t.Fatalf("dataPath mode = %v (err %v), want 0644", st, err)
	}
}
