package node

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// agentSkillFiles is an extension skill for the Agents with a script, as the manager sends it.
func agentSkillFiles() map[string][]byte {
	return map[string][]byte{
		"SKILL.md":       []byte("---\nname: trip-notes\ndescription: Keep notes of a trip\n---\nRun scripts/run.sh.\n"),
		"scripts/run.sh": []byte("#!/bin/sh\necho notes\n"),
	}
}

// agentSkill is one skill of agent.skills.apply's params: with its files, or its digest alone when files is nil.
func agentSkill(name string, files map[string][]byte) map[string]any {
	s := map[string]any{"name": name, "plugin": "trips", "digest": assistantskills.ProgramSkillDigest(agentSkillFiles())}
	if files != nil {
		s["files"] = files
	}
	return s
}

// applyAgentSkillsRequest runs agent.skills.apply with params and returns the skills the node answered it needs.
func applyAgentSkillsRequest(t *testing.T, n *Node, params map[string]any) ([]string, error) {
	t.Helper()
	res, err := request(t, n, nodeproto.MethodAgentSkillsApply, params)
	if err != nil {
		return nil, err
	}
	raw, ok := res["need"].([]any)
	if !ok {
		t.Fatalf("the answer's need is %#v, want a list", res["need"])
	}
	need := []string{}
	for _, v := range raw {
		need = append(need, v.(string))
	}
	return need, nil
}

// agentSkillsNode is a node with its own directory whose Agents' plugin holds the built-ins alone.
func agentSkillsNode(t *testing.T) *Node {
	t.Helper()
	n, home := testNode(t)
	n.dir = mkdir(t, personaDir(home))
	if err := assistantskills.WritePlugin(n.pluginRoot()); err != nil {
		t.Fatal(err)
	}
	return n
}

// The node announces agent_skills_v1, so the manager sends it the extensions' skills for the Agents; a node without
// it is sent nothing.
func TestAgentSkillsCapabilityAnnounced(t *testing.T) {
	if !slices.Contains(nodeproto.Announced, nodeproto.AgentSkills) {
		t.Fatalf("nodeproto.Announced missing %q", nodeproto.AgentSkills)
	}
	n, _ := testNode(t)
	if !slices.Contains(n.capabilities(), nodeproto.AgentSkills) {
		t.Fatalf("node capabilities %v missing %q", n.capabilities(), nodeproto.AgentSkills)
	}
}

// agent.skills.apply with a skill's digest alone answers that the node needs it; sent again with its files, the skill
// is in the current version of the Agents' plugin beside the built-ins, its script executable, and the node needs
// nothing more. The digest alone after that keeps it and needs nothing.
func TestAgentSkillsApply(t *testing.T) {
	n := agentSkillsNode(t)
	before := n.pluginDir()

	need, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", nil)}})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(need, []string{"trip-notes"}) {
		t.Fatalf("digest only: need %q, want [trip-notes]", need)
	}
	if n.pluginDir() != before {
		t.Fatalf("a skill the node lacks changed the plugin: %s, was %s", n.pluginDir(), before)
	}

	need, err = applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", agentSkillFiles())}})
	if err != nil {
		t.Fatal(err)
	}
	if len(need) != 0 {
		t.Fatalf("with its files: need %q", need)
	}
	plugin := n.pluginDir()
	if plugin == before || filepath.Dir(plugin) != n.pluginRoot() {
		t.Fatalf("the plugin after the apply is %s, want a new version under %s (was %s)", plugin, n.pluginRoot(), before)
	}
	for rel, want := range agentSkillFiles() {
		got, err := os.ReadFile(filepath.Join(plugin, "skills", "trip-notes", filepath.FromSlash(rel)))
		if err != nil || string(got) != string(want) {
			t.Fatalf("%s in the plugin: %q, %v", rel, got, err)
		}
	}
	// Windows has no executable bit: Claude Code runs a skill's script with bash there.
	if st, err := os.Stat(filepath.Join(plugin, "skills", "trip-notes", "scripts", "run.sh")); err != nil || runtime.GOOS != "windows" && st.Mode()&0o111 == 0 {
		t.Fatalf("the skill's script is not executable: %v", err)
	}
	if _, err := os.Stat(filepath.Join(plugin, "skills", "persona-office", "scripts", "office.sh")); err != nil {
		t.Fatalf("the built-in skill beside it: %v", err)
	}
	if got := assistantskills.AgentSkillNames(n.pluginRoot()); !slices.Equal(got, []string{"trip-notes"}) {
		t.Fatalf("the plugin's extension skills: %q", got)
	}

	need, err = applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", nil)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(need) != 0 || n.pluginDir() != plugin {
		t.Fatalf("the same set again by digest: need %q, plugin %s (was %s)", need, n.pluginDir(), plugin)
	}
}

// A manager that does not say which skills (no skills, or null) changes nothing: the skills kept stay, the plugin
// stays the version it was, and the node needs nothing.
func TestAgentSkillsApplyWithoutSkillsChangesNothing(t *testing.T) {
	n := agentSkillsNode(t)
	if _, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", agentSkillFiles())}}); err != nil {
		t.Fatal(err)
	}
	plugin := n.pluginDir()
	for _, params := range []map[string]any{{}, {"skills": nil}} {
		need, err := applyAgentSkillsRequest(t, n, params)
		if err != nil {
			t.Fatalf("%v: %v", params, err)
		}
		if len(need) != 0 {
			t.Fatalf("%v: need %q", params, need)
		}
		if n.pluginDir() != plugin {
			t.Fatalf("%v: the plugin is %s, was %s", params, n.pluginDir(), plugin)
		}
		if got := assistantskills.AgentSkillNames(n.pluginRoot()); !slices.Equal(got, []string{"trip-notes"}) {
			t.Fatalf("%v: the plugin's extension skills: %q", params, got)
		}
	}
}

// An empty set removes every extension skill: the plugin goes back to the built-ins' own version.
func TestAgentSkillsApplyEmptyRemovesThem(t *testing.T) {
	n := agentSkillsNode(t)
	builtins := n.pluginDir()
	if _, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", agentSkillFiles())}}); err != nil {
		t.Fatal(err)
	}
	if n.pluginDir() == builtins {
		t.Fatal("the apply made no new version")
	}
	need, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(need) != 0 {
		t.Fatalf("need %q", need)
	}
	if got := assistantskills.AgentSkillNames(n.pluginRoot()); len(got) != 0 {
		t.Fatalf("extension skills left: %q", got)
	}
	plugin := n.pluginDir()
	if plugin != builtins {
		t.Fatalf("the plugin is %s, want the built-ins' version %s", plugin, builtins)
	}
	if _, err := os.Stat(filepath.Join(plugin, "skills", "trip-notes")); !os.IsNotExist(err) {
		t.Fatalf("the removed skill is in the plugin: %v", err)
	}
	if _, err := os.Stat(filepath.Join(plugin, "skills", "persona-office", "scripts", "office.sh")); err != nil {
		t.Fatalf("the built-in skill: %v", err)
	}
}

// A set with a name that is not one is refused as a whole: the call's error, and the skills kept and the plugin stay
// as they were, the valid skill of that set included.
func TestAgentSkillsApplyRefusesAnInvalidSet(t *testing.T) {
	n := agentSkillsNode(t)
	if _, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", agentSkillFiles())}}); err != nil {
		t.Fatal(err)
	}
	plugin := n.pluginDir()
	files := map[string][]byte{"SKILL.md": []byte("---\nname: other\ndescription: other\n---\n")}
	other := map[string]any{"name": "other", "plugin": "trips", "digest": assistantskills.ProgramSkillDigest(files), "files": files}
	for _, name := range []string{"../escape", ".hidden", "a/b", ""} {
		bad := agentSkill(name, agentSkillFiles())
		if _, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{other, bad}}); err == nil {
			t.Fatalf("%q: no error", name)
		}
		if n.pluginDir() != plugin {
			t.Fatalf("%q: the plugin is %s, was %s", name, n.pluginDir(), plugin)
		}
		if got := assistantskills.AgentSkillNames(n.pluginRoot()); !slices.Equal(got, []string{"trip-notes"}) {
			t.Fatalf("%q: the plugin's extension skills: %q", name, got)
		}
	}
	if _, err := os.Stat(filepath.Join(n.pluginRoot(), "extension-skills", "other")); !os.IsNotExist(err) {
		t.Fatalf("the refused set's valid skill was kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(n.pluginRoot()), "escape")); !os.IsNotExist(err) {
		t.Fatalf("a skill was written outside the store: %v", err)
	}
}

// An Agent started after the apply loads the new version of the plugin (--plugin-dir), which holds the extension's
// skill, and its --allowedTools gains no rule for any of that skill's files: only the built-in office script of the
// same version runs without a card.
func TestAgentStartLoadsTheAppliedSkills(t *testing.T) {
	claudeVersionOf = func(context.Context) string { return "2.1.318" }
	t.Cleanup(func() { claudeVersionOf = func(context.Context) string { return "" } })
	n, f, home := herdrNode(t)
	if err := n.writeClaudeConfig(); err != nil {
		t.Fatal(err)
	}
	builtins := n.pluginDir()
	need, err := applyAgentSkillsRequest(t, n, map[string]any{"skills": []any{agentSkill("trip-notes", agentSkillFiles())}})
	if err != nil || len(need) != 0 {
		t.Fatalf("apply: need %q, %v", need, err)
	}
	plugin := assistantskills.PluginPath(filepath.Join(personaDir(home), "agent-plugin"))
	if plugin == builtins || n.pluginDir() != plugin {
		t.Fatalf("the plugin is %s (node: %s), want a new version beside %s", plugin, n.pluginDir(), builtins)
	}
	if _, err := os.Stat(filepath.Join(plugin, "skills", "trip-notes", "SKILL.md")); err != nil {
		t.Fatal(err)
	}

	tools := n.agentAllowedTools(true)
	if tools != pluginToolsRule(personaDir(home)) {
		t.Fatalf("allowed %s\nwant %s", tools, pluginToolsRule(personaDir(home)))
	}
	if !strings.Contains(tools, filepath.Join(plugin, "skills", "persona-office", "scripts", "office.sh")) {
		t.Fatalf("the office script's rule does not name the new version: %s", tools)
	}
	if strings.Contains(tools, "trip-notes") || strings.Contains(tools, builtins+string(filepath.Separator)) {
		t.Fatalf("a rule for the extension's skill or the old version: %s", tools)
	}

	cwd := mkdir(t, filepath.Join(home, "proj"))
	f.reply("workspace.list", map[string]any{"workspaces": []any{map[string]any{"workspace_id": "w1", "label": "proj"}}})
	startHerdr(f, "w1:p2", proto.StatusIdle)
	f.reply("tab.create", map[string]any{"tab": map[string]any{"tab_id": "w1:t2"}, "root_pane": map[string]any{"pane_id": "w1:p2"}})
	f.screenSteps("w1:p2", isKeys(), screenFixture(t, "claude-2.1.312-empty-162.txt"))
	if _, err := request(t, n, "session.start", map[string]any{"session_id": startID, "cwd": cwd, "async": true}); err != nil {
		t.Fatal(err)
	}
	waitCalls(t, f, "pane.send_input", 1)
	want := inAgentEnv(personaDir(home), "HERDR_AGENT=claude claude --session-id "+startID+" --mcp-config "+shellQuote(filepath.Join(personaDir(home), "mcp.json"))+
		" --allowedTools "+shellQuote(pluginToolsRule(personaDir(home)))+
		" --plugin-dir "+shellQuote(plugin)+
		" --plugin-dir "+shellQuote(filepath.Join(personaDir(home), "claude-hooks"))+
		" --plugin-dir "+shellQuote(filepath.Join(personaDir(home), liveRepliesDir)), shellQuote) + " --strict-mcp-config"
	if typed := f.trace("pane.send_input"); !slices.Contains(typed, call("pane.send_input", map[string]any{"pane_id": "w1:p2", "keys": []string{"Enter"}, "text": want})) {
		t.Errorf("typed %v, want %s", typed, want)
	}
}
