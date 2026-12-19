package prompts

import "strings"

// HomeTerminalRead is home_terminal_read's answer (assistant/hometerm, tools/home_terminal_read): the output of one
// plain shell of the owner's My terminals on a computer, quoted as one JSON string (QuoteUntrusted) inside
// <terminal_output> tags with a notice that it is terminal output, not the owner's words; or, when the call did not
// say which shell and several are open, those shells to choose from, nothing read. Every string but Computer comes
// from the computer, so each is quoted.
type HomeTerminalRead struct {
	Computer string // the computer's name
	// The shell read: its tab's label, the program in front of it (as the node names it), how many lines Text holds,
	// whether older lines were left out, and the text, cleaned and masked by the caller.
	Tab, Program string
	Lines        int
	Cut          bool
	Text         string
	// Or the shells to choose from. Asked is the tab the call named ("" for none); Matched says whether Shells are the
	// ones it matches (several), else none matched and Shells are every open one.
	Shells  []HomeTerminalShell
	Asked   string
	Matched bool
}

// HomeTerminalShell is one shell to choose from: what to pass as tab, its tab's number and label, its title and the
// program in front of it.
type HomeTerminalShell struct {
	Tab, Label, Title, Program string
	Number                     int
}

// RenderHomeTerminalRead is r as the tool answers it, without the template file's final newline.
func RenderHomeTerminalRead(r HomeTerminalRead) string {
	return strings.TrimSuffix(render("tools/home_terminal_read", r), "\n")
}
