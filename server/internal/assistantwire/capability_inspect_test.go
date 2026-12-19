package assistantwire

import "testing"

func TestValidSkillInspectFile(t *testing.T) {
	for _, name := range []string{
		"SKILL.md", "references/help.md", "references/sub dir/extra.md", "references/a/b/c/d/e/f/g/file.txt",
	} {
		if !ValidSkillInspectFile(name) {
			t.Errorf("rejected visible skill file %q", name)
		}
	}
	for _, name := range []string{
		"", "references", "/SKILL.md", "references/..", "references/../SKILL.md", "references//help.md", "references/./help.md",
		"references/a/b/c/d/e/f/g/h/file.txt", "references/.private", "references/.hidden/help.md", "references/file\x00.md",
		`references\file.md`, `C:\SKILL.md`, `references/a:stream`, "notes.md", "scripts/run.sh",
	} {
		if ValidSkillInspectFile(name) {
			t.Errorf("allowed out-of-scope skill file %q", name)
		}
	}
}
