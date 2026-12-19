package assistantskills

import (
	"io/fs"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// LocateSharedSkill applies the same precedence and opt-ins as skills.list without reading any skill bodies.
func LocateSharedSkill(user string, selection Selection, name string) (source assistantwire.SkillInspectSource, embedded fs.FS, dir string) {
	for _, skill := range sharedSkills(user, selection) {
		if skill.Name == name {
			return skill.location(user)
		}
	}
	return "", nil, ""
}

func (s Skill) location(user string) (source assistantwire.SkillInspectSource, embedded fs.FS, dir string) {
	switch s.Source {
	case "builtin":
		files, _ := fs.Sub(builtin, s.Name)
		return assistantwire.SkillInspectBuiltin, files, ""
	case "plugin":
		return assistantwire.SkillInspectExtension, nil, filepath.Join(PluginDir(), s.Name)
	case "user":
		return assistantwire.SkillInspectUser, nil, filepath.Join(user, s.Name)
	}
	return "", nil, ""
}
