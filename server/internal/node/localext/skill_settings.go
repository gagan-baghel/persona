package localext

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantskills"
)

// SkillSettings reads one JSON settings layer into a map. A missing file is an
// empty map; a file holding JSON null is a nil map.
type SkillSettings func(path string) (map[string]any, error)

// SkillManagedSettings reads the administrator's managed-settings layers in
// Claude Code's merge order.
type SkillManagedSettings func() ([]map[string]any, error)

// VisibleClaudeSkills filters Claude skill entries by the profile, project and
// managed settings policy. The readers are injected by the node root so the
// host paths and its test-managed path variables stay the single source of
// truth; the merge and refusal rules are the pure core.
func VisibleClaudeSkills(entries []assistantskills.Entry, profile, cwd string,
	readSettings SkillSettings, readManaged SkillManagedSettings, launcherSettings ...map[string]any) ([]assistantskills.Entry, error) {
	// Never read the server-policy cache, which may contain credentials: its presence alone refuses.
	if _, err := os.Stat(filepath.Join(profile, "remote-settings.json")); !errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("skill catalog is unavailable while a managed policy may apply")
	}
	// The administrator's files go through the same checks as every other layer below (#9862), so one that only sets
	// hooks restricts nothing. Failing to read one refuses, as does a policy helper: its output would replace them, and
	// this adapter never runs it.
	managed, err := readManaged()
	if err != nil {
		return nil, errors.New("skill catalog is unavailable while a managed policy cannot be read")
	}
	for _, settings := range managed {
		if settings["policyHelper"] != nil {
			return nil, errors.New("skill catalog is unavailable while a managed policy may apply")
		}
	}
	layers := []map[string]any{}
	for _, file := range []string{filepath.Join(profile, "settings.json"), filepath.Join(cwd, ".claude", "settings.json"), filepath.Join(cwd, ".claude", "settings.local.json")} {
		settings, err := readSettings(file)
		if err != nil {
			return nil, err
		}
		layers = append(layers, settings)
	}
	overrides := map[string]string{}
	// Lowest first, so a later layer's skillOverrides entry replaces an earlier one's and the managed ones, last, win.
	for _, settings := range append(append(layers, launcherSettings...), managed...) {
		// true or a non-empty list; a value Claude Code cannot read may lock too.
		strict := settings["strictPluginOnlyCustomization"]
		if list, ok := strict.([]any); strict != nil && strict != false && (!ok || len(list) > 0) {
			// Do not bypass policies whose effective roots this bounded adapter cannot establish.
			return nil, errors.New("skill catalog is unavailable under this customization policy")
		}
		if permissions, _ := settings["permissions"].(map[string]any); permissions != nil {
			for _, mode := range []string{"deny", "ask"} {
				rules, _ := permissions[mode].([]any)
				for _, value := range rules {
					rule, _ := value.(string)
					if rule == "Skill" || strings.HasPrefix(rule, "Skill(") {
						// Exact-file instructions must not work around a native Skill gate. Refuse
						// the bounded adapter rather than guess its rule/approval semantics.
						return nil, errors.New("skill catalog is unavailable under this skill permission policy")
					}
				}
			}
		}
		if values, _ := settings["skillOverrides"].(map[string]any); values != nil {
			for key, value := range values {
				if state, ok := value.(string); ok { // Claude Code drops an entry it cannot read
					overrides[key] = state
				}
			}
		}
	}
	out := entries[:0]
	for _, e := range entries {
		if overrides[e.Name] != "off" {
			out = append(out, e)
		}
	}
	return out, nil
}

// ReadClaudeManagedSettings reads the administrator's settings files for Claude
// Code on every system, each system's in the order Claude Code merges them:
// managed-settings.json, then the *.json files in managed-settings.d
// alphabetically, hidden ones left out. A missing file or directory holds no
// policy; one that cannot be read, or holds no JSON object, is an error. The
// path lists are supplied by the root, which owns the platform/default
// variables and their test overrides.
func ReadClaudeManagedSettings(macFiles, macDirs, linuxFiles, linuxDirs []string, programFiles string, readSettings SkillSettings) ([]map[string]any, error) {
	systems := [][2][]string{{macFiles, macDirs}, {linuxFiles, linuxDirs}}
	if programFiles != "" {
		root := filepath.Join(programFiles, "ClaudeCode")
		systems = append(systems, [2][]string{{filepath.Join(root, "managed-settings.json")}, {filepath.Join(root, "managed-settings.d")}})
	}
	var out []map[string]any
	for _, system := range systems {
		files := append([]string{}, system[0]...)
		for _, dir := range system[1] {
			entries, err := os.ReadDir(dir) // sorted by name
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			for _, e := range entries {
				if name := e.Name(); strings.HasSuffix(name, ".json") && !strings.HasPrefix(name, ".") {
					files = append(files, filepath.Join(dir, name))
				}
			}
		}
		for _, file := range files {
			// readSettingsFile gives a missing file as an empty map (no policy) and nil only for a file that holds null.
			settings, err := readSettings(file)
			if err == nil && settings == nil {
				err = errors.New(file + " is not a JSON object")
			}
			if err != nil {
				return nil, err
			}
			out = append(out, settings)
		}
	}
	return out, nil
}
