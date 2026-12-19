package pasted

import (
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Every rule with invented messages: what the owner wrote stays, what looks pasted goes and is named; a message with
// nothing pasted comes back as it is (#28296).
func TestSplit(t *testing.T) {
	const (
		code    = assistantwire.AssistantPastedCode
		quote   = assistantwire.AssistantPastedQuote
		log     = assistantwire.AssistantPastedLog
		forward = assistantwire.AssistantPastedForward
	)
	for _, c := range []struct {
		name, text, own string
		kinds           []assistantwire.AssistantPastedKind
	}{
		{"plain words", "Keep the reply short, please.\nAnd no tables.", "Keep the reply short, please.\nAnd no tables.", nil},
		{"one line that looks like a log", "ERROR: that is what the page said when I opened it", "ERROR: that is what the page said when I opened it", nil},
		{"a fenced block", "Why does this fail?\n```go\nfunc main() {\n\tpanic(1)\n}\n```\nIt worked yesterday.", "Why does this fail?\nIt worked yesterday.", []assistantwire.AssistantPastedKind{code}},
		{"an unclosed fence runs to the end", "Look:\n~~~\nselect 1;\nselect 2;", "Look:", []assistantwire.AssistantPastedKind{code}},
		{"inline backticks are no fence", "Run ```make test``` before you push.", "Run ```make test``` before you push.", nil},
		{"a quoted reply", "> Can we move the meeting to Friday?\n> It clashes with the review.\nFriday works for me.", "Friday works for me.", []assistantwire.AssistantPastedKind{quote}},
		{"a log run", "The deploy broke:\n2026-11-20 08:00:01 INFO starting server\n2026-11-20 08:00:02 ERROR bind: address already in use\nCan you look?", "The deploy broke:\nCan you look?", []assistantwire.AssistantPastedKind{log}},
		{"a Go panic with frames", "panic: runtime error: index out of range\n\ngoroutine 1 [running]:\nmain.main()\n\t/home/u/app/main.go:12 +0x1d\nfix it", "fix it", []assistantwire.AssistantPastedKind{log}},
		{"a Python traceback", "what is this\nTraceback (most recent call last):\n  File \"app.py\", line 3, in <module>\n    run()\nValueError: bad input", "what is this\nValueError: bad input", []assistantwire.AssistantPastedKind{log}},
		{"a forwarded mail", "FYI, see below.\n---------- Forwarded message ---------\nFrom: someone@example.com\nSubject: Invoice\n\nPlease pay by Monday.", "FYI, see below.", []assistantwire.AssistantPastedKind{forward}},
		{"everything pasted", "```\nrm -rf build\n```", "", []assistantwire.AssistantPastedKind{code}},
		{"several kinds, in their order", "> earlier\n```\nx\n```\nok", "ok", []assistantwire.AssistantPastedKind{code, quote}},
	} {
		own, kinds := Split(c.text)
		if own != c.own || !slices.Equal(kinds, c.kinds) {
			t.Errorf("%s: got %q %v, want %q %v", c.name, own, kinds, c.own, c.kinds)
		}
	}
}
