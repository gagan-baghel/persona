package localext

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantskills"
)

// codexSkillList is the subset of a codex app-server skills/list reply the
// catalog projects. It stays unexported; CodexSkillList is its exported alias so
// the node root can decode replies into the same wire shape without turning the
// shape into a counted exported record.
type codexSkillList struct {
	Data []struct {
		Cwd    string `json:"cwd"`
		Skills []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Path        string `json:"path"`
			Scope       string `json:"scope"`
			Enabled     bool   `json:"enabled"`
		} `json:"skills"`
		Errors []json.RawMessage `json:"errors"`
	} `json:"data"`
}

// CodexSkillList is the decoded codex skills/list reply shape.
type CodexSkillList = codexSkillList

// CodexSkillEntries projects a decoded codex skills/list reply into enabled,
// in-cwd, on-disk assistant skill entries. home shortens absolute roots to
// "~/…". It is the pure projection half of the codex skill catalog; the node
// root owns the RPC/probe transport.
func CodexSkillEntries(cwd, home string, out CodexSkillList) ([]assistantskills.Entry, bool, error) {
	entries := []assistantskills.Entry{}
	found, complete := false, true
	for _, data := range out.Data {
		if filepath.Clean(data.Cwd) != filepath.Clean(cwd) {
			continue
		}
		found = true
		complete = complete && len(data.Errors) == 0
		for _, s := range data.Skills {
			if s.Enabled && s.Name != "" && filepath.IsAbs(s.Path) && filepath.Base(s.Path) == "SKILL.md" {
				st, err := os.Stat(s.Path)
				if err != nil || !st.Mode().IsRegular() {
					complete = false
					continue
				}
				path, err := filepath.EvalSymlinks(s.Path)
				if err != nil {
					complete = false
					continue
				}
				root := filepath.Dir(filepath.Dir(s.Path))
				if rel, err := filepath.Rel(home, root); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
					root = "~/" + filepath.ToSlash(rel)
				}
				entries = append(entries, assistantskills.Entry{Name: s.Name, Description: s.Description, Path: path, Directory: filepath.Dir(s.Path),
					Source: s.Scope + " · " + root})
			}
		}
	}
	if !found {
		return nil, false, errors.New("runtime returned no skill inventory for this directory")
	}
	return entries, complete, nil
}
