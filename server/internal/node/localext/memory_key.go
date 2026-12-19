package localext

import (
	"path/filepath"
	"strings"
)

// MemoryKey is how Claude Code names cwd's project directory (it encodes the
// resolved path).
func MemoryKey(cwd string) string {
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = real
	}
	return projectKeyRe.ReplaceAllString(cwd, "-")
}

// MemoryFrontmatter reads name and description from a note's leading --- block.
func MemoryFrontmatter(text string) (name, description string) {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
		return "", ""
	}
	for _, l := range lines[1:] {
		l = strings.TrimRight(l, "\r")
		if strings.TrimSpace(l) == "---" {
			break
		}
		if v, ok := strings.CutPrefix(l, "name:"); ok {
			name = strings.Trim(strings.TrimSpace(v), `"'`)
		}
		if v, ok := strings.CutPrefix(l, "description:"); ok {
			description = strings.Trim(strings.TrimSpace(v), `"'`)
		}
	}
	return name, description
}

// MemoryIndexLine is the MEMORY.md line for a note: the one its own copy's index
// has, else one made from the note's frontmatter (its name and description).
func MemoryIndexLine(index, name string, data []byte) string {
	if line, ok := memoryIndexLineOf(index, name); ok {
		return line
	}
	title, hook := MemoryFrontmatter(string(data))
	if title == "" {
		title = strings.TrimSuffix(name, ".md")
	}
	line := "- [" + title + "](" + name + ")"
	if hook != "" {
		line += " — " + hook
	}
	return line
}
