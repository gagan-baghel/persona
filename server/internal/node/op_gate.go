package node

// The 1Password CLI inside the sessions Persona starts (#17679, the follow-up of the 1Password extension's quiet asks).
// 1Password authorizes `op` per process chain: the resident node and its extension hold one approval, and any Agent,
// terminal or script that starts `op` itself is another chain, so a Mac without Touch ID leaves an approval dialog
// nobody can answer until it expires. An Agent Persona starts may run `op` in Bash; the sessions Persona starts load
// the PreToolUse hooks (doctor.go hookSettingsForOS), and this decides those commands here, at once, with no card. The
// calls that never prompt (`op --version`, `op whoami`) pass, and so does everything when a service-account token is
// set; the rest is refused with the node and extension tools that keep the secret out of the model's context. What a
// script does once it runs, the sessions the user starts themselves (their global hooks only report, globalhooks.go),
// and any other program that starts `op` are not covered; docs/extensions/secret-providers.md says so.

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/shellcmd"
	"mvdan.cc/sh/v3/syntax"
)

// opGateOS is the system the gate runs on (tests set it): the per-process approval is the Mac App's, so elsewhere the
// CLI has no such prompt and nothing is refused.
var opGateOS = runtime.GOOS

// opServiceAccountEnv is 1Password's service-account token: it authorizes without the desktop app, so a command that
// carries it never opens a prompt. Persona does not use one, but an owner who does is not blocked.
const opServiceAccountEnv = "OP_SERVICE_ACCOUNT_TOKEN"

// opWrappers/opShellControls/opWrapperValues are the shared shell-wrapper classification in the neutral shellcmd
// leaf; the Cua Driver gate (computer-use nodecua) follows the identical wrapper chains.
var opWrappers = shellcmd.WrapperPrograms

var opShellControls = shellcmd.ShellControlWords

// stripLineContinuations removes POSIX backslash-newline line continuations so split tokens like `o\\\np`
// are reassembled before fallback word matching.
func stripLineContinuations(command string) string {
	return strings.NewReplacer("\\\r\n", "", "\\\n", "").Replace(command)
}

// shellWordsMention finds a gate word after the shell removes line continuations, quotes, and escapes: `o'p'` runs `op`.
func shellWordsMention(command, word string) bool {
	cleaned := strings.NewReplacer("'", "", "\"", "", "\\", "").Replace(stripLineContinuations(command))
	for _, token := range strings.FieldsFunc(cleaned, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r' || strings.ContainsRune(";&|(){}<>", r)
	}) {
		if token == word || filepath.Base(token) == word {
			return true
		}
	}
	return false
}

func shellQuotesBalanced(command string) bool {
	var single, double bool
	escaped := false
	atWordStart := true
	inComment := false
	for _, r := range command {
		if inComment {
			if r == '\n' {
				inComment = false
				atWordStart = true
			}
			continue
		}
		if escaped {
			escaped = false
			atWordStart = false
			continue
		}
		if r == '\\' && !single {
			escaped = true
			continue
		}
		if !single && !double && atWordStart && r == '#' {
			inComment = true
			continue
		}
		switch {
		case r == '\'' && !double:
			single = !single
			atWordStart = false
		case r == '"' && !single:
			double = !double
			atWordStart = false
		case !single && !double && (r == ' ' || r == '\t' || r == '\n' || r == '\r' || strings.ContainsRune(";&|(){}<>", r)):
			atWordStart = true
		default:
			atWordStart = false
		}
	}
	return !single && !double
}

// opFallbackMatches checks an unparseable (or too-deeply-nested) command for a potential op call, handling
// backslash-newline continuations and heredocs whose bodies contain apostrophes or unbalanced quotes.
func opFallbackMatches(cmd string) bool {
	return opFallbackMatchesWithContext(cmd, false)
}

func opFallbackMatchesWithContext(cmd string, inShellHeredoc bool) bool {
	norm := stripLineContinuations(cmd)
	if opCallText.MatchString(norm) {
		return true
	}
	if (shellQuotesBalanced(norm) || inShellHeredoc || strings.Contains(norm, "<<")) && shellWordsMention(norm, "op") {
		return true
	}
	return false
}

// shellReadsStdinScript reports whether a sh / bash / zsh invocation (without -c) reads shell commands from stdin.
func shellReadsStdinScript(words []string) bool {
	hasS := false
	for i := 1; i < len(words); i++ {
		w := words[i]
		if w == "--" || w == "-" {
			if hasS || i+1 >= len(words) {
				return true
			}
			arg := words[i+1]
			return arg == "-" || arg == "/dev/stdin"
		}
		if strings.HasPrefix(w, "--") {
			if w == "--rcfile" || w == "--init-file" {
				i++
			}
			continue
		}
		if (strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+")) && len(w) > 1 {
			for j := 1; j < len(w); j++ {
				ch := w[j]
				if w[0] == '-' && ch == 's' {
					hasS = true
				}
				if ch == 'o' || ch == 'O' {
					if j+1 == len(w) && i+1 < len(words) {
						i++
					}
					break
				}
			}
			continue
		}
		if hasS {
			return true
		}
		return w == "-" || w == "/dev/stdin"
	}
	return true
}

// shellCommandString extracts the command_string operand from sh / bash / zsh invocations when -c is set,
// handling combined short options (e.g. -cu, -ce, -co errexit), post--c flags/options (-u, -o/+o opt, --norc,
// --rcfile file), and explicit option terminators (-- or -).
func shellCommandString(words []string) (string, bool) {
	hasC := false
	for i := 1; i < len(words); i++ {
		w := words[i]
		if w == "--" || w == "-" {
			if hasC && i+1 < len(words) {
				return words[i+1], true
			}
			return "", false
		}
		if strings.HasPrefix(w, "--") {
			if w == "--rcfile" || w == "--init-file" {
				i++
			}
			continue
		}
		if (strings.HasPrefix(w, "-") || strings.HasPrefix(w, "+")) && len(w) > 1 {
			for j := 1; j < len(w); j++ {
				ch := w[j]
				if w[0] == '-' && ch == 'c' {
					hasC = true
				}
				if ch == 'o' || ch == 'O' {
					if j+1 == len(w) && i+1 < len(words) {
						i++
					}
					break
				}
			}
			continue
		}
		if hasC {
			return w, true
		}
		return "", false
	}
	return "", false
}

var opWrapperValues = shellcmd.WrapperValueOptions

// opCallText looks like an op command somewhere in a command that shellcmd cannot follow: only then is it refused
// without being read.
var opCallText = lazyre.New(`(?:^|[\s;&|(){}])(?:[^\s;&|(){}]*/)?(?:\$?'op'|\$?"op"|op)(?:[\s;&|(){}]|$)`)

// opCall is one `op …` a Bash command runs; serviceAccount is set when its segment carries OP_SERVICE_ACCOUNT_TOKEN.
type opCall struct {
	words          []string
	serviceAccount bool
}

// opCalls is the `op …` commands a Bash command runs: op as the program of a simple command (after variable assignments
// and wrappers such as env, sudo or timeout), inside sh / bash / zsh -c, or in a command substitution. A mention of op
// as an argument (grep, a commit message) is none. ok is false when a command that looks like an op call cannot be
// followed (a heredoc, a subshell, unbalanced quotes): the gate then refuses rather than guess. This is a best effort:
// a script can start op in ways a command line does not show.
func opCalls(cmd string) (calls []opCall, ok bool) {
	return opCallsDepth(cmd, false, 0, false)
}

func opCallsDepth(cmd string, serviceAccount bool, depth int, inShellHeredoc bool) (calls []opCall, ok bool) {
	segs, ok := shellcmd.Split(cmd)
	if !ok {
		if astCalls, astOK, parsed := opCallsAST(cmd, serviceAccount, depth); parsed {
			return astCalls, astOK
		}
		if opFallbackMatchesWithContext(cmd, inShellHeredoc) {
			return nil, false
		}
		return nil, true
	}
	for _, s := range segs {
		if depth > 2 {
			for _, nested := range s.Nested {
				if opFallbackMatches(nested) {
					return nil, false
				}
			}
		} else {
			for _, nested := range s.Nested {
				inner, ok := opCallsDepth(nested, serviceAccount, depth+1, false)
				if !ok {
					return nil, false
				}
				calls = append(calls, inner...)
			}
		}
		segCalls, _, _, segOK := opAnalyzeCallWords(s.Words, serviceAccount, depth)
		if !segOK {
			return nil, false
		}
		calls = append(calls, segCalls...)
	}
	return calls, true
}

func opASTWord(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var b strings.Builder
	var walk func(parts []syntax.WordPart, inDblQuotes bool)
	walk = func(parts []syntax.WordPart, inDblQuotes bool) {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				shellcmd.WriteUnescapedLiteral(&b, p.Value, inDblQuotes)
			case *syntax.SglQuoted:
				b.WriteString(p.Value)
			case *syntax.DblQuoted:
				walk(p.Parts, true)
			default:
				_ = syntax.NewPrinter().Print(&b, part)
			}
		}
	}
	walk(w.Parts, false)
	return b.String()
}

// opCallsAST inspects commands that shellcmd.Split does not follow (heredocs, subshells, brace groups, case,
// process substitutions, ANSI-C quotes, complex parameter expansions) via mvdan.cc/sh/v3/syntax so mentions of "op"
// inside heredoc data, arguments, comments, variable names, or case patterns are not falsely refused as op invocations.
func opCallsAST(cmd string, serviceAccount bool, depth int) (calls []opCall, ok bool, parsed bool) {
	tree, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return nil, false, false
	}
	walkOK := true
	syntax.Walk(tree, func(node syntax.Node) bool {
		if !walkOK || node == nil {
			return false
		}
		stmt, isStmt := node.(*syntax.Stmt)
		if !isStmt {
			return true
		}
		call, isCall := stmt.Cmd.(*syntax.CallExpr)
		if !isCall {
			return true
		}
		words := make([]string, 0, len(call.Assigns)+len(call.Args))
		for _, a := range call.Assigns {
			if a.Name == nil || a.Naked || a.Append || a.Index != nil || a.Array != nil {
				continue
			}
			val := ""
			if a.Value != nil {
				val = opASTWord(a.Value)
			}
			words = append(words, a.Name.Value+"="+val)
		}
		for _, arg := range call.Args {
			words = append(words, opASTWord(arg))
		}
		segCalls, readsStdin, segServiceAccount, segOK := opAnalyzeCallWords(words, serviceAccount, depth)
		if !segOK {
			walkOK = false
			return false
		}
		calls = append(calls, segCalls...)
		if readsStdin {
			for _, r := range stmt.Redirs {
				var hdocText string
				switch r.Op {
				case syntax.Hdoc, syntax.DashHdoc:
					if r.Hdoc == nil {
						continue
					}
					var buf bytes.Buffer
					if err := syntax.NewPrinter().Print(&buf, r.Hdoc); err != nil {
						walkOK = false
						return false
					}
					hdocText = buf.String()
				case syntax.WordHdoc:
					if r.Word == nil {
						continue
					}
					hdocText = opASTWord(r.Word)
				default:
					continue
				}
				if depth > 2 {
					if opFallbackMatchesWithContext(hdocText, true) {
						walkOK = false
						return false
					}
					continue
				}
				inner, innerOK := opCallsDepth(hdocText, segServiceAccount, depth+1, true)
				if !innerOK {
					walkOK = false
					return false
				}
				calls = append(calls, inner...)
			}
		}
		return true
	})
	return calls, walkOK, true
}

func opAnalyzeCallWords(words []string, serviceAccount bool, depth int) (calls []opCall, shellReadsStdin bool, segmentServiceAccount bool, ok bool) {
	segmentServiceAccount = serviceAccount
	for len(words) > 0 && opShellControls[words[0]] {
		words = words[1:]
	}
	commandLookup := false
	envSplitExpansions := 0
	expandEnvSplit := func(splitStr string, remaining []string) ([]string, bool) {
		if envSplitExpansions >= 4 {
			return nil, false
		}
		envSplitExpansions++
		if splitSegs, splitOK := shellcmd.Split(splitStr); splitOK && len(splitSegs) == 1 && len(splitSegs[0].Nested) == 0 && splitSegs[0].Redirect == "" {
			return append(append([]string(nil), splitSegs[0].Words...), remaining...), true
		}
		if depth > 2 {
			if opFallbackMatches(splitStr) {
				return nil, false
			}
			return remaining, true
		}
		inner, innerOK := opCallsDepth(splitStr, segmentServiceAccount, depth+1, false)
		if !innerOK {
			return nil, false
		}
		calls = append(calls, inner...)
		return remaining, true
	}
	for {
		for len(words) > 0 && isAssignment(words[0]) {
			if k, v, _ := strings.Cut(words[0], "="); k == opServiceAccountEnv {
				segmentServiceAccount = v != ""
			}
			words = words[1:]
		}
		if len(words) == 0 || !opWrappers[filepath.Base(words[0])] {
			break
		}
		name := filepath.Base(words[0])
		words = words[1:]
		if name == "command" {
			lookup, allValid := false, true
			for len(words) > 0 && strings.HasPrefix(words[0], "-") && words[0] != "-" {
				w := words[0]
				words = words[1:]
				if w == "--" {
					break
				}
				isLookup, valid := isCommandLookupFlag(w)
				if !valid {
					allValid = false
				} else if isLookup {
					lookup = true
				}
			}
			if allValid && lookup {
				commandLookup = true
				break
			}
			continue
		}
		for len(words) > 0 && strings.HasPrefix(words[0], "-") {
			w := words[0]
			words = words[1:]
			if w == "--" {
				break
			}
			if name == "env" {
				if w == "-" || w == "--ignore-environment" {
					segmentServiceAccount = false
					continue
				}
				if w == "--unset" {
					if len(words) > 0 {
						if words[0] == opServiceAccountEnv {
							segmentServiceAccount = false
						}
						words = words[1:]
					}
					continue
				}
				if strings.HasPrefix(w, "--unset=") {
					if strings.TrimPrefix(w, "--unset=") == opServiceAccountEnv {
						segmentServiceAccount = false
					}
					continue
				}
				if w == "--split-string" {
					if len(words) == 0 {
						break
					}
					splitStr := words[0]
					var expanded bool
					words, expanded = expandEnvSplit(splitStr, words[1:])
					if !expanded {
						return nil, false, segmentServiceAccount, false
					}
					continue
				}
				if strings.HasPrefix(w, "--split-string=") {
					var expanded bool
					words, expanded = expandEnvSplit(strings.TrimPrefix(w, "--split-string="), words)
					if !expanded {
						return nil, false, segmentServiceAccount, false
					}
					continue
				}
				if strings.HasPrefix(w, "--") {
					if !strings.Contains(w, "=") && opWrapperValues[name][w] && len(words) > 0 {
						words = words[1:]
					}
					continue
				}
				for j := 1; j < len(w); j++ {
					switch w[j] {
					case 'i':
						segmentServiceAccount = false
					case 'u':
						var varName string
						if j+1 < len(w) {
							varName = w[j+1:]
						} else if len(words) > 0 {
							varName = words[0]
							words = words[1:]
						}
						if varName == opServiceAccountEnv {
							segmentServiceAccount = false
						}
						j = len(w)
					case 'S':
						var splitStr string
						if j+1 < len(w) {
							splitStr = w[j+1:]
						} else if len(words) > 0 {
							splitStr = words[0]
							words = words[1:]
						} else {
							j = len(w)
							break
						}
						var expanded bool
						words, expanded = expandEnvSplit(splitStr, words)
						if !expanded {
							return nil, false, segmentServiceAccount, false
						}
						j = len(w)
					case 'C', 'P':
						if j+1 == len(w) && len(words) > 0 {
							words = words[1:]
						}
						j = len(w)
					}
				}
				continue
			}
			if strings.Contains(w, "=") {
				continue // --option=value
			}
			if opWrapperValues[name][w] && len(words) > 0 {
				words = words[1:]
			}
		}
		switch name {
		case "timeout":
			if len(words) > 0 {
				words = words[1:] // the duration before the program
			}
		case "env":
			for len(words) > 0 && isAssignment(words[0]) {
				if k, v, _ := strings.Cut(words[0], "="); k == opServiceAccountEnv {
					segmentServiceAccount = v != ""
				}
				words = words[1:]
			}
		}
	}
	if len(words) == 0 || commandLookup {
		return calls, false, segmentServiceAccount, true
	}
	switch filepath.Base(words[0]) {
	case "sh", "bash", "zsh":
		if cmdStr, found := shellCommandString(words); found {
			if depth > 2 {
				return nil, false, segmentServiceAccount, !opFallbackMatches(cmdStr)
			}
			inner, innerOK := opCallsDepth(cmdStr, segmentServiceAccount, depth+1, false)
			if !innerOK {
				return nil, false, segmentServiceAccount, false
			}
			calls = append(calls, inner...)
			return calls, false, segmentServiceAccount, true
		}
		return calls, shellReadsStdinScript(words), segmentServiceAccount, true
	}
	if filepath.Base(words[0]) == "op" {
		calls = append(calls, opCall{words: words, serviceAccount: segmentServiceAccount})
	}
	return calls, false, segmentServiceAccount, true
}

// opGateApplies: the gate is the Mac App's approval, and a service-account token in the hook's own environment
// authorizes without it.
func opGateApplies() bool {
	return opGateOS == "darwin" && os.Getenv(opServiceAccountEnv) == ""
}

// opBashVerdict is why a Bash command running op is refused, "" to let it go.
func opBashVerdict(cmd string) string {
	if !opGateApplies() {
		return ""
	}
	calls, ok := opCalls(cmd)
	if !ok {
		return "Refused: Persona could not follow this command's op call to check it. Use " +
			"`personad tool onepassword_vaults`, `personad tool onepassword_search`, or `personad tool onepassword_item` " +
			"for read-only metadata, `agent_start` with `secret_env` to read a secret, or " +
			"`personad tool secret_store --from-file -` to write one."
	}
	for _, call := range calls {
		if call.serviceAccount || opAllowed(call.words[1:]) {
			continue
		}
		return "Refused: an Agent Persona starts must not run the 1Password CLI directly. 1Password authorizes op per " +
			"process chain, so a call from this Agent's shell asks for an approval nobody may be able to answer. " +
			"Use `personad tool onepassword_vaults`, `personad tool onepassword_search`, or `personad tool onepassword_item` " +
			"to look up a reference, `agent_start` with `secret_env` to read a secret, or " +
			"`personad tool secret_store --from-file -` to write one."
	}
	return ""
}

// opAllowed: the calls that never open an approval. Everything else is refused.
func opAllowed(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "--version", "-v", "version", "whoami":
		return true
	}
	return false
}
