package node

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/identity"
)

// grantedOfficeProgram is where the office extension's program is in a persona-office skill on this computer.
var grantedOfficeProgram = assistantskills.ProgramFile("office", runtime.GOOS)

// grantedOfficeFiles are the office extension's persona-office skill: its own SKILL.md and its program, no office.sh.
func grantedOfficeFiles() map[string][]byte {
	return map[string][]byte{
		"SKILL.md":           []byte("---\nname: persona-office\ndescription: the office extension's\n---\nRun bin/office.\n"),
		grantedOfficeProgram: []byte("the office program"),
	}
}

// grantedOfficeSkill is the office extension's persona-office as agent.skills.apply sends it, granted the built-in's
// place, with its files.
func grantedOfficeSkill() map[string]any {
	files := grantedOfficeFiles()
	return map[string]any{"name": "persona-office", "plugin": "office", "digest": assistantskills.ProgramSkillDigest(files),
		"files": files, "programs": []string{"office"}, "granted": true}
}

// An Agent Persona starts with a plugin version that holds the office extension's granted persona-office is allowed
// exactly that skill's program without asking, at the path the node wrote it to, and no longer the built-in's office.sh,
// which that version does not carry: the same for the version a start reads once and names in --plugin-dir.
func TestAgentAllowsTheGrantedOfficeProgram(t *testing.T) {
	n := agentSkillsNode(t)
	before := n.pluginDir()
	script := filepath.Join(before, "skills", "persona-office", "scripts", "office.sh")
	if got := strings.Split(n.agentAllowedTools(true), ","); !slices.Contains(got, noAskRule(script)) {
		t.Fatalf("the built-ins' plugin without the office.sh rule: %q", got)
	}

	need, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{grantedOfficeSkill()}})
	if err != nil {
		t.Fatal(err)
	}
	if len(need) != 0 {
		t.Fatalf("with its files: need %q", need)
	}
	plugin := n.pluginDir()
	if plugin == before || filepath.Dir(plugin) != n.pluginRoot() {
		t.Fatalf("the plugin after the grant is %s (was %s)", plugin, before)
	}
	program := filepath.Join(plugin, "skills", "persona-office", filepath.FromSlash(grantedOfficeProgram))
	if !filepath.IsAbs(program) {
		t.Fatalf("the program's path %s is not absolute", program)
	}
	want := append(compat.MCPAllowedToolNames(assistantwire.AgentOwnTools, true), "Bash("+program+" *)")
	for _, got := range []string{n.agentAllowedTools(true), n.agentAllowedToolsWith(plugin)} {
		if tools := strings.Split(got, ","); !slices.Equal(tools, want) {
			t.Fatalf("allowed %q\nwant %q", tools, want)
		}
		if strings.Contains(got, "office.sh") {
			t.Fatalf("the built-in's office.sh rule beside the granted skill: %s", got)
		}
	}
	if _, err := os.Lstat(filepath.Join(plugin, "skills", "persona-office", "scripts", "office.sh")); !os.IsNotExist(err) {
		t.Fatalf("the granted version carries the built-in's office.sh: %v", err)
	}
	// The version before keeps its own rule for the sessions that loaded it.
	if got := strings.Split(n.agentAllowedToolsWith(before), ","); !slices.Contains(got, noAskRule(script)) || slices.Contains(got, "Bash("+program+" *)") {
		t.Fatalf("the built-ins' version: %q", got)
	}
}

// The same persona-office without the grant (or another extension's) never takes the built-in's place for the Agents:
// the plugin keeps the built-in office and its office.sh rule, and no program of the skill runs without asking.
func TestAgentKeepsTheOfficeScriptWithoutTheGrant(t *testing.T) {
	for name, change := range map[string]func(map[string]any){
		"not granted":       func(s map[string]any) { delete(s, "granted") },
		"another extension": func(s map[string]any) { s["plugin"] = "ext.office" },
	} {
		t.Run(name, func(t *testing.T) {
			n := agentSkillsNode(t)
			before := n.pluginDir()
			skill := grantedOfficeSkill()
			change(skill)
			if need, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{skill}}); err != nil || len(need) != 0 {
				t.Fatalf("apply: need %q, err %v", need, err)
			}
			if got := n.pluginDir(); got != before {
				t.Fatalf("an ungranted persona-office moved the plugin to %s", got)
			}
			script := filepath.Join(before, "skills", "persona-office", "scripts", "office.sh")
			want := append(compat.MCPAllowedToolNames(assistantwire.AgentOwnTools, true), noAskRule(script))
			if got := strings.Split(n.agentAllowedTools(true), ","); !slices.Equal(got, want) {
				t.Fatalf("allowed %q\nwant %q", got, want)
			}
		})
	}
}

// The assistant whose skills hold the copy of the office extension's granted persona-office (the plugin skills'
// record grants it, Sync copied it in over the built-in, a user's persona-office notwithstanding) is allowed that
// copy's program at its exact path, and not the built-in's office.sh. A copy changed on disk loses the rule; once the
// manager no longer grants it, the next Sync puts the built-in back with its office.sh rule.
func TestAssistantAllowsTheGrantedOfficeProgram(t *testing.T) {
	plugins := t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	n, home := testNode(t)
	skills := filepath.Join(identity.AssistantDir(home), ".claude", "skills")
	script := filepath.Join(skills, "persona-office", "scripts", "office.sh")
	program := filepath.Join(skills, "persona-office", filepath.FromSlash(grantedOfficeProgram))
	user := t.TempDir()
	writeFile(t, filepath.Join(user, "persona-office", "SKILL.md"), "---\nname: persona-office\ndescription: mine\n---\n")

	files := grantedOfficeFiles()
	office := assistantskills.PluginSkill{Name: "persona-office", Plugin: "office", Digest: assistantskills.ProgramSkillDigest(files),
		Files: files, Programs: []string{"office"}, Granted: true}
	if need, err := assistantskills.ApplyPlugins(plugins, []assistantskills.PluginSkill{office}); err != nil || len(need) != 0 {
		t.Fatalf("apply plugins: need %v, err %v", need, err)
	}
	if err := assistantskills.Sync(skills, user, assistantskills.Selection{}, t.Logf); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(filepath.Join(skills, "persona-office")); err != nil || !st.IsDir() {
		t.Fatalf("persona-office after Sync is not a copy: %v", err)
	}
	if got := readFileString(t, filepath.Join(skills, "persona-office", "SKILL.md")); got != string(files["SKILL.md"]) {
		t.Fatalf("the assistant's persona-office is not the granted one: %q", got)
	}
	want := assistantAllowedTools + ",Bash(" + program + " *)"
	if got := n.assistantTools(false); got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}

	// The copy changed on disk is no longer the one granted.
	writeFile(t, program, "not the program granted")
	if got := n.assistantTools(false); got != assistantAllowedTools {
		t.Fatalf("a changed copy keeps the rule: %s", got)
	}

	// Revoked: the manager sends it without the grant; the next Sync restores the built-in and its rule.
	office.Granted = false
	if _, err := assistantskills.ApplyPlugins(plugins, []assistantskills.PluginSkill{office}); err != nil {
		t.Fatal(err)
	}
	if err := assistantskills.Sync(skills, user, assistantskills.Selection{}, t.Logf); err != nil {
		t.Fatal(err)
	}
	if got, want := n.assistantTools(false), assistantAllowedTools+",Bash(sh "+script+" *)"; got != want {
		t.Fatalf("after the revoke: %s\nwant %s", got, want)
	}
	if _, err := os.Lstat(program); !os.IsNotExist(err) {
		t.Fatalf("the granted program stayed after the revoke: %v", err)
	}
}

// readFileString reads p, failing the test when it cannot.
func readFileString(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A running Claude assistant reads its no-ask rules only at start: once they change under it (the built-in's script
// written, a granted skill come or gone), the next idle message resumes it in a fresh process (instructionsStale); while
// they stay, it is left running.
func TestAssistantRestartsWhenItsNoAskRulesChange(t *testing.T) {
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", t.TempDir())
	cwd, skills := t.TempDir(), filepath.Join(t.TempDir(), ".claude", "skills")
	p := &assistantProc{agent: "claude", cwd: cwd, instructions: instructionsDigest(cwd), noAskSkills: skills,
		noAsk: assistantskills.NoAskKey(skills)}
	if p.instructionsStale() {
		t.Fatal("nothing changed, yet stale")
	}
	if err := assistantskills.Sync(skills, t.TempDir(), assistantskills.Selection{}, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	if !p.instructionsStale() {
		t.Fatal("its no-ask rules changed under it, yet not stale")
	}
	p.noAsk = assistantskills.NoAskKey(skills)
	if p.instructionsStale() {
		t.Fatal("started with the rules of now, yet stale")
	}
	codex := &assistantProc{agent: "codex", cwd: cwd, instructions: instructionsDigest(cwd), noAskSkills: skills}
	if codex.instructionsStale() {
		t.Fatal("Codex's app-server is left as it is")
	}
}
