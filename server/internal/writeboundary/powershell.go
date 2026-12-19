package writeboundary

import (
	"strings"
	"unicode"
)

// checkPowerShell accepts one plain read. PowerShell expressions, pipelines and
// writes require the boundary decision because their syntax differs from Bash.
func (b Boundary) checkPowerShell(command string) Decision {
	if len(command) > maxShellBytes || strings.ContainsAny(command, "\r\n`$;&|<>(){}'\"@,#[]") ||
		strings.ContainsFunc(command, func(r rune) bool { return unicode.IsControl(r) && r != '\t' }) {
		return b.violation("unverified PowerShell script", "PowerShell")
	}
	parts := strings.Fields(command)
	if len(parts) == 0 {
		return b.violation("unverified PowerShell command", "PowerShell")
	}
	executable := strings.TrimSuffix(strings.ToLower(parts[0]), ".exe")
	args := make([]shellWord, 0, len(parts)-1)
	for _, arg := range parts[1:] {
		args = append(args, shellWord{text: arg})
	}
	switch executable {
	case "git":
		if sub, ok := readOnlyGit(args); !ok {
			return b.violation("Git command can write", "git "+sub)
		}
	case "gh":
		if !readOnlyGH(args) {
			return b.violation("unverified GitHub CLI command", operation("gh", args))
		}
	case "get-childitem", "get-content", "get-item", "get-location", "select-string", "test-path":
	default:
		return b.violation("unverified PowerShell command", parts[0])
	}
	return Decision{}
}
