package screen

import (
	"crypto/sha256"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const progressSpinners = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏✶✻✽✢✳*·•◦"
const progressNumber = `\d[\d,]*(?:\.\d+)?`
const progressDuration = `\d+(?:\.\d+)?(?:ms|s|m|h|d)`

var (
	progressStatusRE = lazyre.New(`^((?:Working|Thinking)(?:…|\.{3})?)(?:[ \t]+(.*))?$`)
	claudeSpinnerRE  = lazyre.New(`^(\p{Lu}[\p{L}-]*(?:…|\.{3}))(?:[ \t]+(.*))?$`)
	progressTicksRE  = lazyre.New(`(?i)^(?:(?:(?:elapsed(?: time)?|thought for)[: \t]+)?(?:` +
		progressDuration + `(?:[ \t]+` + progressDuration + `)*|\d{1,2}:\d{2}(?::\d{2})?)|` +
		`(?:[↑↓↕][ \t]*)?` + progressNumber + `(?:[kmg])?[ \t]*(?:tokens?|bytes?|[kmgt]i?b|b)(?:/s)?(?:[ \t]+(?:in|out|used))?|` +
		`(?:tokens?|bytes?)[: \t]+` + progressNumber + `[kmg]?)$`)
)

// ProgressFingerprint hashes visible pane text with terminal control sequences
// and live TUI spinner counters removed. Numeric text and indentation in the
// conversation and command output still count as progress.
func ProgressFingerprint(text string) [sha256.Size]byte {
	var visible strings.Builder
	for row := range strings.SplitSeq(ansi.Strip(text), "\n") {
		row = progressScreenRow(strings.TrimRight(row, " \t\r"))
		if row != "" {
			visible.WriteString(row)
			visible.WriteByte('\n')
		}
	}
	return sha256.Sum256([]byte(visible.String()))
}

func progressScreenRow(row string) string {
	label := strings.TrimSpace(row)
	first, size := utf8.DecodeRuneInString(label)
	spinner := strings.ContainsRune(progressSpinners, first)
	second, _ := utf8.DecodeRuneInString(label[size:])
	if spinner && (size == len(label) || unicode.IsSpace(second) || second == '(') {
		label = strings.TrimSpace(label[size:])
		if label == "" || progressCounterOnly(label) {
			return ""
		}
	}
	status := progressStatusRE.FindStringSubmatch(label)
	if status == nil && spinner {
		status = claudeSpinnerRE.FindStringSubmatch(label)
	}
	if status == nil || status[2] == "" && !spinner {
		return row
	}
	details := status[2]
	if strings.HasPrefix(details, "(") {
		fields, suffix, ok := strings.Cut(details[1:], ")")
		if ok {
			kept := withoutProgressTicks(fields)
			if kept != "" {
				kept = " (" + kept + ")"
			}
			return status[1] + kept + strings.TrimRight(suffix, " \t")
		}
	}
	if kept := withoutProgressTicks(details); kept != "" {
		return status[1] + " " + kept
	}
	return status[1]
}

func progressCounterOnly(text string) bool {
	if rest, ok := strings.CutPrefix(text, "("); ok {
		if fields, closed := strings.CutSuffix(rest, ")"); closed {
			text = fields
		}
	}
	return withoutProgressTicks(text) == ""
}

func withoutProgressTicks(text string) string {
	var kept []string
	for _, field := range strings.FieldsFunc(text, func(r rune) bool { return r == '·' || r == '•' || r == '|' }) {
		if field = strings.TrimSpace(field); field != "" && !progressTicksRE.MatchString(field) {
			kept = append(kept, field)
		}
	}
	return strings.Join(kept, " · ")
}
