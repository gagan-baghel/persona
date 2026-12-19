package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// programPackage is a package whose skill "docs" carries the program "docs" for linux-amd64, darwin-arm64 and
// windows-amd64 (the Windows build inside the skill's own directory, the others beside it), and whose skill "plain"
// has none. builds are the contents of each build by platform.
func programPackage(t *testing.T, builds map[string][]byte) string {
	t.Helper()
	dir := declarativePackage(t, `{"manifest_version": 1, "id": "docs", "name": "Docs", "version": "1.0.0", "contributes": {
		"skills": [{"id": "docs", "dir": "skills/docs", "programs": {"docs": {
			"linux-amd64": "bin/docs-linux-amd64", "darwin-arm64": "bin/docs-darwin-arm64",
			"windows-amd64": "skills/docs/bin/docs-windows-amd64.exe"}}},
			{"id": "plain", "dir": "skills/plain"}]}}`)
	write := func(rel string, b []byte) {
		at := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(at, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("skills/docs/SKILL.md", []byte("# docs\nRun bin/docs.\n"))
	write("skills/plain/SKILL.md", []byte("# plain\n"))
	write("bin/docs-linux-amd64", builds["linux-amd64"])
	write("bin/docs-darwin-arm64", builds["darwin-arm64"])
	write("skills/docs/bin/docs-windows-amd64.exe", builds["windows-amd64"])
	return dir
}

// programMachine adds a machine of goos / goarch the hub knows.
func programMachine(h *Manager, id, goos, goarch string) {
	m := &Machine{cfg: MachineConfig{ID: id, Name: id}, online: true, info: proto.NodeInfo{OS: goos, Arch: goarch}}
	h.fleetMu.Lock()
	defer h.fleetMu.Unlock()
	if h.byID == nil {
		h.byID = map[string]*Machine{}
	}
	h.machines = append(h.machines, m)
	h.byID[id] = m
}

// assistantSkills are the skills plugins.assistant gives machine, by name, as the assistant's computer decodes them.
func assistantSkills(t *testing.T, h *Manager, machine string) map[string]assistantskills.PluginSkill {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"machine_id": machine})
	res, err := h.assistantAppCall(context.Background(), assistantwire.AppCall{AppID: assistantwire.AppPlugins, Method: assistantwire.PluginsAssistant, Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	var out struct {
		Skills []assistantskills.PluginSkill `json:"skills"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	by := map[string]assistantskills.PluginSkill{}
	for _, s := range out.Skills {
		by[s.Name] = s
	}
	return by
}

// skillsNeed is what the assistant's computer says after assistant.prepare when it lacks names.
func skillsNeed(t *testing.T, h *Manager, machine string, names ...string) {
	t.Helper()
	raw, _ := json.Marshal(map[string]any{"machine_id": machine, "names": names})
	if _, err := h.assistantAppCall(context.Background(), assistantwire.AppCall{AppID: assistantwire.AppPlugins, Method: assistantwire.PluginsSkillsNeed, Params: raw}); err != nil {
		t.Fatal(err)
	}
}

// A skill's programs go to the assistant's computer for its own platform only: the digest first, the files once the
// node says it lacks them, the build at bin/<name> (bin/<name>.exe on Windows), no other platform's build with it,
// and the skill not at all where a program has no build. A skill without programs goes as before.
func TestSkillProgramsByPlatform(t *testing.T) {
	h, _ := extensionTestHub(t)
	builds := map[string][]byte{"linux-amd64": []byte("ELF linux"), "darwin-arm64": []byte("Mach-O darwin"), "windows-amd64": []byte("MZ windows")}
	installForTest(t, h, programPackage(t, builds))
	programMachine(h, "lin", "linux", "amd64")
	programMachine(h, "mac", "darwin", "arm64")
	programMachine(h, "win", "windows", "amd64")
	programMachine(h, "pi", "linux", "arm64")

	lin := assistantSkills(t, h, "lin")
	if s := lin["docs"]; s.Files != nil || s.Digest == "" || !slices.Equal(s.Programs, []string{"docs"}) {
		t.Fatalf("digest first, no files: %+v", s)
	}
	if s := lin["plain"]; s.Files == nil || s.Programs != nil {
		t.Fatalf("a skill without programs goes with its files the first time, as before: %+v", s)
	}
	if mac := assistantSkills(t, h, "mac"); mac["docs"].Digest == lin["docs"].Digest {
		t.Fatal("each platform's build has its own digest")
	}
	if pi := assistantSkills(t, h, "pi"); len(pi) != 1 || pi["plain"].Name == "" {
		t.Fatalf("no build for linux-arm64: the skill stays away, the other goes: %v", pi)
	}
	if unknown := assistantSkills(t, h, "nosuch"); len(unknown) != 1 || unknown["plain"].Name == "" {
		t.Fatalf("an unknown platform gets no program skill: %v", unknown)
	}

	if again := assistantSkills(t, h, "lin"); again["docs"].Files != nil {
		t.Fatal("still no files before the node asks")
	}
	skillsNeed(t, h, "lin", "docs")
	got := assistantSkills(t, h, "lin")["docs"]
	want := map[string]string{"SKILL.md": "# docs\nRun bin/docs.\n", "bin/docs": "ELF linux"}
	if len(got.Files) != len(want) {
		t.Fatalf("only this platform's build, at bin/docs: %v", keys(got.Files))
	}
	for name, body := range want {
		if string(got.Files[name]) != body {
			t.Fatalf("%s = %q, want %q", name, got.Files[name], body)
		}
	}
	if got.Digest != lin["docs"].Digest || assistantskills.ProgramSkillDigest(got.Files) != got.Digest {
		t.Fatal("the files hash to the digest sent first")
	}
	if after := assistantSkills(t, h, "lin"); after["docs"].Files != nil {
		t.Fatal("the files go once")
	}

	skillsNeed(t, h, "win", "docs")
	win := assistantSkills(t, h, "win")["docs"]
	if string(win.Files["bin/docs.exe"]) != "MZ windows" || len(win.Files) != 2 {
		t.Fatalf("Windows gets bin/docs.exe, and the build in the skill's directory is not sent twice: %v", keys(win.Files))
	}

	skillsNeed(t, h, "lin", "plain")
	if s := assistantSkills(t, h, "lin")["plain"]; s.Files == nil {
		t.Fatal("a skill without programs the node lacks goes again, as before")
	}
}

// The digest of a build is read once per (extension, version, platform): a message does not read the builds again,
// another version or platform does, and a build that changed under the hub is not sent with the old digest.
func TestSkillProgramsDigestCache(t *testing.T) {
	h, _ := extensionTestHub(t)
	builds := map[string][]byte{"linux-amd64": []byte("v1 linux"), "darwin-arm64": []byte("v1 darwin"), "windows-amd64": []byte("v1 windows")}
	installForTest(t, h, programPackage(t, builds))
	ps := h.extensions
	p := ps.reg.Get("docs")
	item := p.Manifest.Skills()[0]

	first, ok, err := ps.programSkill(p, item, "linux-amd64")
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	build := filepath.Join(p.Dir, "bin", "docs-linux-amd64")
	if err := os.WriteFile(build, []byte("changed in place"), 0o755); err != nil {
		t.Fatal(err)
	}
	if hit, _, _ := ps.programSkill(p, item, "linux-amd64"); hit.digest != first.digest {
		t.Fatal("the same version and platform: the cached digest, the build not read again")
	}
	if other, _, _ := ps.programSkill(p, item, "darwin-arm64"); other.digest == first.digest {
		t.Fatal("another platform: its own digest")
	}
	next := *p
	next.Record.Version = "1.0.1"
	if miss, _, _ := ps.programSkill(&next, item, "linux-amd64"); miss.digest == first.digest {
		t.Fatal("another version: read again")
	}
	reloaded := *p
	m := *p.Full
	reloaded.Full = &m
	if miss, _, _ := ps.programSkill(&reloaded, item, "linux-amd64"); miss.digest == first.digest {
		t.Fatal("another package of the same version (a reinstall): read again")
	}

	programMachine(h, "lin", "linux", "amd64")
	skillsNeed(t, h, "lin", "docs")
	if s := assistantSkills(t, h, "lin")["docs"]; s.Files != nil {
		t.Fatal("bytes that no longer hash to the digest listed are not sent")
	}
}

// The 8 MB a plugin's skills may weigh are counted after the platform filter: a skill whose builds together are far
// over it goes to a platform whose own build fits, not to one whose does not.
func TestSkillProgramsSizePerPlatform(t *testing.T) {
	h, _ := extensionTestHub(t)
	big := bytes.Repeat([]byte{1}, extensionSkillMost+1)
	five := bytes.Repeat([]byte{2}, 5<<20)
	installForTest(t, h, programPackage(t, map[string][]byte{"linux-amd64": five, "darwin-arm64": five, "windows-amd64": big}))
	programMachine(h, "lin", "linux", "amd64")
	programMachine(h, "win", "windows", "amd64")
	if s := assistantSkills(t, h, "lin"); s["docs"].Digest == "" {
		t.Fatal("5 MB for linux-amd64 fits, though all builds together are 18 MB")
	}
	if s := assistantSkills(t, h, "win"); s["docs"].Name != "" || s["plain"].Name == "" {
		t.Fatalf("over 8 MB for windows-amd64: not sent, the other skill still is: %v", s)
	}
}

// The whole loop between the hub and this computer's node: digest first, the node asks, the files come, the node
// checks them and keeps the program executable at bin/<name>; then it has it and asks no more.
func TestSkillProgramsNeedLoop(t *testing.T) {
	h, _ := extensionTestHub(t)
	here := runtime.GOOS + "-" + runtime.GOARCH
	builds := map[string][]byte{"linux-amd64": []byte("linux build"), "darwin-arm64": []byte("darwin build"), "windows-amd64": []byte("windows build")}
	if _, ok := builds[here]; !ok {
		t.Skipf("no build in the fixture for %s", here)
	}
	installForTest(t, h, programPackage(t, builds))
	programMachine(h, "here", runtime.GOOS, runtime.GOARCH)
	dir := t.TempDir()

	prepare := func() []string {
		var skills []assistantskills.PluginSkill
		for _, s := range assistantSkills(t, h, "here") {
			skills = append(skills, s)
		}
		slices.SortFunc(skills, func(a, b assistantskills.PluginSkill) int { return strings.Compare(a.Name, b.Name) })
		need, err := assistantskills.ApplyPlugins(dir, skills)
		if err != nil {
			t.Fatal(err)
		}
		if len(need) > 0 {
			skillsNeed(t, h, "here", need...)
		}
		return need
	}
	if need := prepare(); !slices.Equal(need, []string{"docs"}) {
		t.Fatalf("the first prepare asks for the program skill only: %v", need)
	}
	if need := prepare(); len(need) != 0 {
		t.Fatalf("its files came: %v", need)
	}
	if need := prepare(); len(need) != 0 {
		t.Fatalf("kept: %v", need)
	}
	prog := filepath.Join(dir, "docs", filepath.FromSlash(assistantskills.ProgramFile("docs", runtime.GOOS)))
	b, err := os.ReadFile(prog)
	if err != nil || !bytes.Equal(b, builds[here]) {
		t.Fatalf("%s: %q %v", prog, b, err)
	}
	if st, _ := os.Stat(prog); runtime.GOOS != "windows" && st.Mode().Perm()&0o111 == 0 {
		t.Fatalf("not executable: %v", st.Mode())
	}
}

func keys(m map[string][]byte) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}
