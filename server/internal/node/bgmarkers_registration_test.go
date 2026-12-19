package node

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"testing"
)

// trackedBackgroundTools reads the tool names transcript.trackBackground switches on, from its source.
func trackedBackgroundTools(t *testing.T) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../transcript/background.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range f.Decls {
		fn, ok := d.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "trackBackground" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok || sw.Tag == nil {
				return true
			}
			if id, ok := sw.Tag.(*ast.Ident); !ok || id.Name != "name" {
				return true
			}
			for _, s := range sw.Body.List {
				for _, e := range s.(*ast.CaseClause).List {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						v, _ := strconv.Unquote(lit.Value)
						names = append(names, v)
					}
				}
			}
			return false
		})
	}
	return names
}

// TestBackgroundToolsHaveMarkers: every background tool transcript.trackBackground knows must also start a line the
// node's background scan reads (bgMarkers), or a session whose turn ended with that tool still running reads as done
// (docs/lessons/agents.md, "background tools").
func TestBackgroundToolsHaveMarkers(t *testing.T) {
	names := trackedBackgroundTools(t)
	for _, want := range []string{"Agent", "Monitor", "Workflow", "ScheduleWakeup", "CronCreate", "TaskStop"} {
		if !slices.Contains(names, want) {
			t.Fatalf("trackBackground no longer switches on %q (found %v): update this test's parser", want, names)
		}
	}
	m := bgMatch()
	for _, name := range names {
		input := `{}`
		if name == "Bash" || name == "PowerShell" { // only a background shell call is a background task (#25670)
			input = `{"command":"sleep 60","run_in_background":true}`
		}
		line := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"` + name + `","input":` + input + `}]}}`
		if !m.Match([]byte(line)) {
			t.Errorf("transcript.trackBackground handles %q but no node bgMarkers entry matches its tool_use line; add one in bgscan.go", name)
		}
	}
}
