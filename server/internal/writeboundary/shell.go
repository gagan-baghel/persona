package writeboundary

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/shellcmd"
	"mvdan.cc/sh/v3/syntax"
)

const (
	maxShellDepth = 16
	maxShellBytes = 4 * 1024 * 1024
)

type shellState struct {
	cwds []string
	vars map[string]string
}

func (s *shellState) fork() *shellState {
	return &shellState{cwds: slices.Clone(s.cwds), vars: maps.Clone(s.vars)}
}

func (s *shellState) join(other *shellState) {
	for _, cwd := range other.cwds {
		if !slices.Contains(s.cwds, cwd) {
			s.cwds = append(s.cwds, cwd)
		}
	}
	if len(s.cwds) > 16 {
		s.cwds = []string{""}
	}
	for name, value := range s.vars {
		if v, ok := other.vars[name]; !ok || value != v {
			delete(s.vars, name)
		}
	}
}

type shellWord struct {
	text    string
	dynamic bool
}

type shellCheck struct {
	Boundary
	first Decision
}

// CheckCommand reads the shell AST and checks every reachable invocation and file redirection.
// A clean result leaves read-only commands and proven local writes under the existing shell permission policy.
func (b Boundary) CheckCommand(cwd, command string) Decision {
	if !b.active() {
		return Decision{}
	}
	if strings.TrimSpace(command) == "" || len(command) > maxShellBytes {
		return b.violation("unverified shell command", "Bash")
	}
	check := shellCheck{Boundary: b}
	s := &shellState{cwds: []string{cwd}, vars: map[string]string{"HOME": b.home}}
	check.script(command, s, 0)
	return check.first
}

func (c *shellCheck) refuse(kind, target string) {
	if c.first.Action() == Pass {
		c.first = c.violation(kind, target)
	}
}

func (c *shellCheck) script(source string, state *shellState, depth int) {
	if depth > maxShellDepth {
		c.refuse("shell nesting cannot be verified", "Bash")
		return
	}
	tree, err := shellcmd.ParseAST(source)
	if err != nil {
		c.refuse("unverified shell syntax", "Bash")
		return
	}
	c.statements(tree.Stmts, state, depth)
}

func (c *shellCheck) statements(stmts []*syntax.Stmt, state *shellState, depth int) {
	for _, stmt := range stmts {
		if c.first.Action() != Pass {
			return
		}
		c.statement(stmt, state, depth)
	}
}

func (c *shellCheck) statement(stmt *syntax.Stmt, state *shellState, depth int) {
	if stmt == nil || c.first.Action() != Pass {
		return
	}
	if depth > maxShellDepth {
		c.refuse("shell nesting cannot be verified", "Bash")
		return
	}
	if stmt.Background {
		state = state.fork()
	}
	for _, redir := range stmt.Redirs {
		target := c.word(redir.Word, state, depth)
		c.embedded(redir.Hdoc, state, depth)
		if shellcmd.WritesFile(redir.Op) {
			c.writeTarget(state, target, false, true)
		}
		// >& without an explicit descriptor can be a file redirect in Bash or Zsh.
		if redir.Op == syntax.DplOut && (target.dynamic || target.text != "-" && strings.Trim(target.text, "0123456789") != "") {
			c.writeTarget(state, target, false, true)
		}
	}
	switch command := stmt.Cmd.(type) {
	case nil:
		return
	case *syntax.CallExpr:
		c.call(command, state, depth)
	case *syntax.BinaryCmd:
		c.binary(command, state, depth)
	case *syntax.Block:
		c.statements(command.Stmts, state, depth+1)
	case *syntax.Subshell:
		c.statements(command.Stmts, state.fork(), depth+1)
	case *syntax.TimeClause:
		c.statement(command.Stmt, state, depth+1)
	case *syntax.DeclClause:
		if command.Variant.Value != "export" && command.Variant.Value != "readonly" {
			c.refuse("unverified shell declaration", command.Variant.Value)
			return
		}
		for _, assignment := range command.Args {
			c.assign(assignment, state, depth)
		}
	case *syntax.IfClause:
		c.conditional(command, state, depth)
	case *syntax.TestClause:
		c.embedded(command, state, depth)
	default:
		c.refuse("unverified shell construct", "Bash")
	}
}

func (c *shellCheck) binary(command *syntax.BinaryCmd, state *shellState, depth int) {
	switch command.Op {
	case syntax.AndStmt, syntax.OrStmt:
		before := state.fork()
		c.statement(command.X, state, depth+1)
		right := state.fork()
		// The first command can fail or be short-circuited, so retain alternative paths for the OR side.
		if command.Op == syntax.OrStmt {
			right.join(before)
		} else if dir, ok := simpleCD(command.X, state); ok {
			// For a single successful cd on the left of &&, the right uses the selected directory.
			right.cwds = []string{dir}
		}
		c.statement(command.Y, right, depth+1)
		state.join(right)
	default:
		c.statement(command.X, state.fork(), depth+1)
		right := state.fork()
		c.statement(command.Y, right, depth+1)
		state.join(right)
	}
}

func (c *shellCheck) conditional(command *syntax.IfClause, state *shellState, depth int) {
	c.statements(command.Cond, state, depth+1)
	then := state.fork()
	c.statements(command.Then, then, depth+1)
	if command.Else != nil {
		c.conditional(command.Else, state, depth+1)
	}
	state.join(then)
}

func (c *shellCheck) embedded(node syntax.Node, state *shellState, depth int) {
	switch n := node.(type) {
	case nil:
		return
	case *syntax.Word:
		if n == nil {
			return
		}
	}
	syntax.Walk(node, func(n syntax.Node) bool {
		switch part := n.(type) {
		case *syntax.CmdSubst:
			c.statements(part.Stmts, state.fork(), depth+1)
			return false
		case *syntax.ProcSubst:
			c.statements(part.Stmts, state.fork(), depth+1)
			return false
		case *syntax.ArithmExp:
			c.refuse("unverified arithmetic expansion", "Bash")
			return false
		case *syntax.ParamExp:
			if part.Exp != nil || part.Index != nil {
				c.refuse("unverified parameter expansion", "Bash")
				return false
			}
		}
		return true
	})
}

func decodeShellWord(word *syntax.Word, vars map[string]string) shellWord {
	value, dynamic, _ := shellcmd.DecodeWord(word, func(name string, quoted bool) (string, bool) {
		v, ok := vars[name]
		return v, ok && (quoted || !strings.ContainsAny(v, " \t\n*?[]{}"))
	})
	if word == nil || len(word.Parts) == 0 {
		return shellWord{text: value, dynamic: dynamic}
	}
	if lit, unquoted := word.Parts[0].(*syntax.Lit); unquoted && strings.HasPrefix(lit.Value, "~") {
		expanded := expandHome(vars["HOME"], value)
		dynamic = dynamic || expanded == value
		value = expanded
	} else if strings.HasPrefix(value, "~") {
		// Keep the distinction between an actual shell tilde expansion and a literal leading tilde.
		value = "./" + value
	}
	for _, part := range word.Parts {
		if lit, ok := part.(*syntax.Lit); ok && strings.ContainsAny(lit.Value, "*?[]{}") {
			dynamic = true
		}
	}
	return shellWord{text: value, dynamic: dynamic}
}

func (c *shellCheck) word(word *syntax.Word, state *shellState, depth int) shellWord {
	c.embedded(word, state, depth)
	return decodeShellWord(word, state.vars)
}

func executableSetting(name string) bool {
	switch name {
	case "PATH", "CDPATH", "IFS", "BASH_ENV", "ENV", "ZDOTDIR", "NODE_OPTIONS", "NODE_PATH", "SHELLOPTS", "BASHOPTS":
		return true
	}
	return strings.HasPrefix(name, "LD_") || strings.HasPrefix(name, "DYLD_") || strings.HasPrefix(name, "GIT_CONFIG") ||
		slices.Contains([]string{"GIT_EXTERNAL_DIFF", "GIT_PAGER", "GIT_EDITOR", "GIT_SEQUENCE_EDITOR", "PAGER", "GH_PAGER"}, name)
}

func (c *shellCheck) assign(assignment *syntax.Assign, state *shellState, depth int) {
	if assignment.Name == nil || assignment.Append || assignment.Array != nil || assignment.Index != nil {
		c.refuse("unverified shell assignment", "Bash")
		return
	}
	name := assignment.Name.Value
	if executableSetting(name) {
		c.refuse("shell execution configuration", name)
		return
	}
	if assignment.Naked {
		return
	}
	value := c.word(assignment.Value, state, depth)
	if value.dynamic {
		delete(state.vars, name)
	} else {
		state.vars[name] = value.text
	}
}

func (c *shellCheck) call(call *syntax.CallExpr, state *shellState, depth int) {
	if len(call.Args) == 0 {
		for _, assignment := range call.Assigns {
			c.assign(assignment, state, depth)
		}
		return
	}
	for _, assignment := range call.Assigns {
		// The inline assignment is visible to the child only. Its expansions still run in this shell.
		c.assign(assignment, state.fork(), depth)
		if assignment.Name != nil && assignment.Name.Value == "HOME" {
			c.refuse("shell execution configuration", "HOME")
		}
	}
	words := make([]shellWord, len(call.Args))
	for i, word := range call.Args {
		words[i] = c.word(word, state, depth)
	}
	c.invoke(words, state, depth)
}

func simpleCD(stmt *syntax.Stmt, state *shellState) (string, bool) {
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || stmt.Negated || stmt.Background || len(stmt.Redirs) != 0 || len(call.Assigns) != 0 || len(call.Args) != 2 || call.Args[0].Lit() != "cd" {
		return "", false
	}
	word := decodeShellWord(call.Args[1], state.vars)
	if word.dynamic || !filepath.IsAbs(word.text) || containsParentComponent(word.text) {
		return "", false
	}
	return resolveWritePath(word.text)
}

func (c *shellCheck) changeDirectory(args []shellWord, state *shellState) {
	if len(args) == 0 {
		args = []shellWord{{text: state.vars["HOME"]}}
	}
	if len(args) != 1 || args[0].dynamic || args[0].text == "" || strings.HasPrefix(args[0].text, "-") {
		state.cwds = []string{""}
		return
	}
	before := state.fork()
	for i, cwd := range state.cwds {
		target := absoluteFrom(cwd, args[0].text)
		if resolved, ok := resolveWritePath(target); ok && !containsParentComponent(target) &&
			(filepath.IsAbs(args[0].text) || strings.HasPrefix(args[0].text, "./")) {
			state.cwds[i] = resolved
		} else {
			state.cwds[i] = ""
		}
	}
	state.join(before)
}

func containsParentComponent(path string) bool {
	return slices.Contains(strings.Split(path, string(filepath.Separator)), "..")
}

func (c *shellCheck) writeTarget(state *shellState, word shellWord, allowRoot, devNull bool) {
	if word.dynamic || word.text == "" {
		c.refuse("unverified shell write target", word.text)
		return
	}
	if devNull && word.text == "/dev/null" {
		return
	}
	for _, cwd := range state.cwds {
		if _, ok := c.writablePath(cwd, word.text, allowRoot); !ok {
			c.refuse("shell write outside writable roots", word.text)
			return
		}
	}
}
