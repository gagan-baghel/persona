// Package pasted tells the owner's own words in a message from text they pasted into it (#28296): a fenced code
// block, lines quoted with ">", a run of log, stack-trace or panic lines, and a forwarded message from its header on.
// It reads the text alone, by fixed rules and no model, so a reader of the owner's words (owner_messages in
// ownerwords/source, assistant.messages in conversationhistory) can leave such parts out. Code the owner wrote by hand
// in a fence counts as code too: what it marks is pasted-looking. A paste is known by its shape only: the node's
// transcript reader drops Claude Code's paste wrapper before the manager reads a line, so where a paste began and
// ended at a computer's terminal is not known here.
//
//persona:layer library
package pasted

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

var (
	// fenceRe opens or closes a fenced code block: three or more backticks (with no backtick after them) or tildes.
	fenceRe = lazyre.New("^ {0,3}(`{3,}[^`]*|~{3,}.*)$")
	quoteRe = lazyre.New(`^ {0,3}>`)
	// forwardRe is a forwarded message's header as mail and chat apps write it; the message goes on to the end.
	forwardRe = lazyre.New(`^\s*(?:-{2,}\s*(?:Forwarded message|Original Message|转发的(?:邮件|消息)|原始邮件|転送されたメッセージ|元のメッセージ)\s*-{2,}|Begin forwarded message:)`) // i18n-ignore: the headers mail apps write
	// logRe is a line a program wrote: a time stamp or a level first, a stack frame, a panic or a traceback's head.
	logRe = lazyre.New(`^\s*(?:\[?\d{4}[-/]\d{2}[-/]\d{2}[ T]\d{2}:\d{2}|\[?\d{2}:\d{2}:\d{2}[.,\]\s]|\[?(?:TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|PANIC|CRITICAL)\]?[\s:]|at \S+[(:]|File "[^"]+", line \d+|Traceback \(most recent call last\):|goroutine \d+ \[|panic: |\S+\.go:\d+|Caused by: |#\d+\s+0x[0-9a-fA-F]+)`)
	// frameRe is a Go stack frame's call line (main.main(), net/http.(*conn).serve(0xc000…)).
	frameRe    = lazyre.New(`^[\w./*()\[\]-]+\(.*\)\s*$`)
	blankRunRe = lazyre.New(`\n{3,}`)
)

// Split is text with its pasted-looking parts taken out (own) and the kinds of those parts, in
// assistantwire.AssistantPastedKinds' order; own is text, trimmed, and kinds nil when nothing looks pasted.
func Split(text string) (own string, kinds []assistantwire.AssistantPastedKind) {
	found := map[assistantwire.AssistantPastedKind]bool{}
	text = strings.TrimSpace(text)
	lines := strings.Split(text, "\n")
	keep := make([]bool, len(lines))
	for i := 0; i < len(lines); {
		switch {
		case fenceRe.MatchString(lines[i]):
			found[assistantwire.AssistantPastedCode] = true
			mark := strings.TrimLeft(lines[i], " ")[:3]
			i++
			for i < len(lines) && !(fenceRe.MatchString(lines[i]) && strings.HasPrefix(strings.TrimLeft(lines[i], " "), mark) &&
				strings.Trim(lines[i], " "+mark[:1]) == "") {
				i++
			}
			i++ // the closing fence, or past the end of an open one
		case quoteRe.MatchString(lines[i]):
			found[assistantwire.AssistantPastedQuote] = true
			i++
		case forwardRe.MatchString(lines[i]):
			found[assistantwire.AssistantPastedForward] = true
			i = len(lines)
		case logRe.MatchString(lines[i]):
			// A run of program lines, with what goes between them (an indented source line or field, a Go frame, a
			// blank line before more of them): two or more make a log; one alone may be the owner's own words.
			j, n := logRun(lines, i)
			if n < 2 {
				keep[i] = true
				i++
				continue
			}
			found[assistantwire.AssistantPastedLog] = true
			i = j
		default:
			keep[i] = true
			i++
		}
	}
	if len(found) == 0 {
		return text, nil
	}
	var b strings.Builder
	for i, l := range lines {
		if keep[i] {
			b.WriteString(l)
			b.WriteByte('\n')
		}
	}
	for _, k := range assistantwire.AssistantPastedKinds {
		if found[k] {
			kinds = append(kinds, k)
		}
	}
	return strings.TrimSpace(blankRunRe.ReplaceAllString(b.String(), "\n\n")), kinds
}

// logRun is where the run of program lines that starts at lines[i] ends, and how many of them logRe matched.
func logRun(lines []string, i int) (end, n int) {
	inside := func(l string) bool { return logRe.MatchString(l) || frameRe.MatchString(l) }
	for end = i; end < len(lines); end++ {
		l := lines[end]
		switch {
		case logRe.MatchString(l):
			n++
		case frameRe.MatchString(l), strings.TrimSpace(l) != "" && l[0] <= ' ':
		case strings.TrimSpace(l) == "" && end+1 < len(lines) && inside(lines[end+1]):
		default:
			return end, n
		}
	}
	return end, n
}
