package screen

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// The Cursor CLI's approval box (cursor-agent 2026.12, testdata/cursor-*.txt): under a rule, the call it asks about,
// a question, an optional reason and letter-key options, the selected one behind an arrow:
//
//	$  git status in .
//
//	Run this command?
//	Not in allowlist: git status
//	 → Run (once) (y)
//	   Add Shell(git status) to allowlist? (tab)
//	   Run Everything (shift+tab)
//	   Skip & tell the agent what to do instead (esc or n)
//
// It has no numbers and its cursor is an arrow, so the generic dialog reader (ParseDialog) does not see it.

// Roles of a Cursor approval option, from its key.
const (
	CursorAllow   = "allow"   // (y): run once
	CursorAlways  = "always"  // (tab): add the call to the allowlist and run
	CursorAll     = "all"     // (shift+tab): run everything from now on
	CursorDecline = "decline" // (esc or n): skip and say what to do instead
)

// cursorOption is one option of a Cursor approval: its label, the key that picks it and its role.
type cursorOption struct {
	label string
	key   string
	role  string
}

// CursorApproval is a Cursor approval box read off the screen.
type CursorApproval struct {
	kind     string // "shell", "write", "mcp" or "" for another question
	question string // "Run this command?"
	command  string // the call it is about, as the box shows it (long ones are cut)
	detail   string // the lines between the question and the options ("Not in allowlist: …")
	options  []cursorOption
	rev      string
}

// Kind is what the box asks about: "shell", "write", "mcp", or "" for another question.
func (a *CursorApproval) Kind() string { return a.kind }

// Question is the box's question ("Run this command?").
func (a *CursorApproval) Question() string { return a.question }

// Command is the call the box is about, as it shows it (a long one is cut).
func (a *CursorApproval) Command() string { return a.command }

// Detail is what the box says between its question and its options ("Not in allowlist: …").
func (a *CursorApproval) Detail() string { return a.detail }

// Rev identifies this box: the same question about the same call reads the same Rev wherever the arrow is.
func (a *CursorApproval) Rev() string { return a.rev }

// Option is the key and label of the option of a role; ok false when the box has none.
func (a *CursorApproval) Option(role string) (key, label string, ok bool) {
	for _, o := range a.options {
		if o.role == role {
			return o.key, o.label, true
		}
	}
	return "", "", false
}

var (
	cursorOptionRE   = lazyre.New(`^\s*(?:→\s*)?(\S.*?)\s+\(([a-z+]+(?: or [a-z+]+)*)\)\s*$`)
	cursorCallRE     = lazyre.New(`^\s*\$\s+(.+?)\s+in\s+\S.*$`)
	cursorRuleRE     = lazyre.New(`^\s*[─━]{8,}\s*$`)
	cursorAllowlistR = lazyre.New(`^\s*Not in allowlist:\s*(.+?)\s*$`)
)

// cursorKey is the key an option's "(…)" names, as the node presses it: a single letter when it offers one ("esc or
// n" is n), else its first word.
func cursorKey(keys string) string {
	parts := strings.Split(keys, " or ")
	for _, p := range parts {
		if len(p) == 1 {
			return p
		}
	}
	if parts[0] == "esc" {
		return "escape"
	}
	return parts[0]
}

func cursorRole(key string) string {
	switch key {
	case "y":
		return CursorAllow
	case "tab":
		return CursorAlways
	case "shift+tab":
		return CursorAll
	case "n", "escape":
		return CursorDecline
	}
	return ""
}

// ReadCursorApproval reads the approval box at the bottom of a Cursor screen (plain text, Plain applied), nil when
// none is there: the options must be the screen's last lines, with an allow (y) and a decline (n) among them, under a
// question.
func ReadCursorApproval(text string) *CursorApproval {
	lines := strings.Split(strings.ReplaceAll(Plain(text), "\r", ""), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	end := len(lines)
	start := end
	var opts []cursorOption
	for start > 0 {
		m := cursorOptionRE.FindStringSubmatch(lines[start-1])
		if m == nil {
			break
		}
		key := cursorKey(m[2])
		opts = append([]cursorOption{{label: strings.TrimSpace(m[1]), key: key, role: cursorRole(key)}}, opts...)
		start--
	}
	if len(opts) < 2 {
		return nil
	}
	a := &CursorApproval{options: opts}
	if _, _, ok := a.Option(CursorAllow); !ok {
		return nil
	}
	if _, _, ok := a.Option(CursorDecline); !ok {
		return nil
	}
	q := -1
	for i := start - 1; i >= 0 && i >= start-6; i-- {
		if t := strings.TrimSpace(lines[i]); strings.HasSuffix(t, "?") {
			q = i
			break
		}
	}
	if q < 0 {
		return nil
	}
	a.question = strings.TrimSpace(lines[q])
	var detail []string
	for _, l := range lines[q+1 : start] {
		if t := strings.TrimSpace(l); t != "" {
			detail = append(detail, t)
			if m := cursorAllowlistR.FindStringSubmatch(t); m != nil && a.command == "" {
				a.command = m[1]
			}
		}
	}
	a.detail = strings.Join(detail, "\n")
	// The call it is about: the lines between the rule above the box and the question.
	var head []string
	for i := q - 1; i >= 0 && i >= q-8; i-- {
		if cursorRuleRE.MatchString(lines[i]) {
			break
		}
		if t := strings.TrimSpace(lines[i]); t != "" {
			head = append([]string{t}, head...)
		}
	}
	if len(head) > 0 {
		if m := cursorCallRE.FindStringSubmatch(head[0]); m != nil {
			a.command = m[1] // the box's own line beats the allowlist's wording
		} else if a.command == "" {
			a.command = strings.Join(head, "\n")
		}
	}
	lq := strings.ToLower(a.question)
	switch {
	case strings.Contains(lq, "command"):
		a.kind = "shell"
	case strings.Contains(lq, "file"):
		a.kind = "write"
	case strings.Contains(lq, "mcp") || strings.Contains(lq, "tool"):
		a.kind = "mcp"
	}
	h := sha256.New()
	h.Write([]byte(a.question + "\x00" + a.command + "\x00" + a.detail))
	for _, o := range opts {
		h.Write([]byte("\x00" + o.label + "\x00" + o.key))
	}
	a.rev = hex.EncodeToString(h.Sum(nil))[:16]
	return a
}
