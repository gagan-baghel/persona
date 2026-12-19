package node_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantskills"
	_ "github.com/nwverse/persona/server/internal/nodecmd" // Bind the built-in skills to the assembled node's commands.
	"github.com/nwverse/persona/server/internal/nodecmd/commandport"
)

// Exercise the skills as the assembled node writes them. The package may replace the script even on
// a node without the CLI. Losing the grant there must leave neither a stale program nor a broken script.
func TestOfficeSkillFollowsCommandAndGrant(t *testing.T) {
	const name = "persona-office"
	_, built := commandport.LookupCommand("office")
	plugins, user, assistant, agents := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("PERSONA_PLUGIN_SKILLS_DIR", plugins)
	program := assistantskills.ProgramFile("office", runtime.GOOS)
	files := map[string][]byte{"SKILL.md": []byte("Office"), program: []byte("package")}
	office := assistantskills.PluginSkill{Name: name, Plugin: "office", Programs: []string{"office"},
		Granted: true, Files: files, Digest: assistantskills.ProgramSkillDigest(files)}

	check := func(step string, skills ...assistantskills.PluginSkill) {
		t.Helper()
		if need, err := assistantskills.ApplyPlugins(plugins, skills); err != nil || len(need) != 0 {
			t.Fatal(need, err)
		}
		if err := assistantskills.Sync(assistant, user, assistantskills.Selection{}, t.Logf); err != nil {
			t.Fatal(err)
		}
		if need, skipped, err := assistantskills.ApplyAgentSkills(agents, skills); err != nil || skipped != nil || len(need) != 0 {
			t.Fatal(need, skipped, err)
		}
		granted := len(skills) != 0 && skills[0].Granted
		script := built && !granted
		var sources, want []string
		for _, s := range assistantskills.List(user, assistantskills.Selection{}) {
			if s.Name == name {
				sources = append(sources, s.Source)
			}
		}
		if granted {
			want = []string{"plugin"}
		} else if built {
			want = []string{"builtin"}
		}
		if !slices.Equal(sources, want) {
			t.Errorf("%s: providers %v, want %v", step, sources, want)
		}
		version := assistantskills.PluginPath(agents)
		for root, allowed := range map[string][]string{
			assistant:                        assistantskills.NoAskAssistantPrograms(assistant),
			filepath.Join(version, "skills"): assistantskills.NoAskPluginPrograms(version),
		} {
			for rel, present := range map[string]bool{"SKILL.md": granted || script, "scripts/office.sh": script, program: granted} {
				at := filepath.Join(root, name, rel)
				if _, err := os.Lstat(at); present && err != nil || !present && !os.IsNotExist(err) {
					t.Errorf("%s: %s present=%t, stat: %v", step, at, present, err)
				}
			}
			if slices.Contains(assistantskills.NoAskScripts(root), filepath.Join(root, name, "scripts/office.sh")) != script ||
				slices.Contains(allowed, filepath.Join(root, name, program)) != granted {
				t.Errorf("%s: unexpected Office permissions in %s", step, root)
			}
		}
	}
	check("fresh")
	check("official", office)
	office.Granted = false
	check("grant withdrawn", office)
	check("removed")
}
