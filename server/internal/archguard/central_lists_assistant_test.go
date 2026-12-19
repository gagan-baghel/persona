package archguard

import (
	"strings"
	"testing"
)

// The freeze of the assistant toolNames literal: the assistant_tool_names row of centralLists (#13401). The four
// kb_history_* tools stay behind the trusted history host (knowledgeuihost.Tools).
// A kernel module adds declared tools with modapi.Host.AddMCPTool, and an
// extension declares them in contributes.mcp_tools. So the literal in internal/assistant/tools.go takes no new name.

// The row is appended from this file, as the proto_features and node_handle_method rows are, so that a PR adding
// another list's row to the literal in central_lists_test.go never meets this one in a hunk, and the test below finds
// it by id, not by index.
func init() {
	centralLists = append(centralLists, centralList{
		id:     "assistant_tool_names",
		source: "internal/assistant/tools.go",
		what:   "entry of the toolNames literal",
		names:  literalEntries("toolNames"),
		seam: "do not add an assistant tool to toolNames: a module declares it in its module.json mcp_tools and adds " +
			"it with modapi.Host.AddMCPTool (or lists it through its provider seam, as knowledgeuihost.Tools does for " +
			"the existing kb_history_* tools), and an extension declares it in " +
			"contributes.mcp_tools (docs/architecture/core-and-modules.md \"Slots\")",
	})
}

// The assistant_tool_names freeze on a planted tools.go: a new entry of the literal, a string or a constant, fails and
// names the seam and the doc; a tool a module declares in its own manifest or seam is no entry of the literal, so the
// unplanted source passes with one; a pending entry passes once its PR merges.
func TestAssistantToolNamesFreeze(t *testing.T) {
	l := centralListByID(t, "assistant_tool_names")
	const src = `package assistant

const pageToolName = "page"

var toolNames = []string{
	"kb_search", "kb_list", "kb_update",
	pageToolName,
}

var otherNames = []string{"kb_history_plan"}
`
	const list = "\"kb_list\"\n\"kb_search\"\n\"kb_update\"\npageToolName\n"
	check := func(src, list string) ([]string, []string) {
		t.Helper()
		failures, notices, err := checkCentralList(l, []byte(src), list)
		if err != nil {
			t.Fatal(err)
		}
		return failures, notices
	}
	if failures, notices := check(src, list); len(failures)+len(notices) != 0 {
		t.Fatalf("unplanted source reports %q, %q", failures, notices)
	}
	for _, c := range []struct {
		at, planted, name string
	}{
		{"var toolNames = []string{\n", "\t\"planted_tool\",\n", `"planted_tool"`},
		{"\tpageToolName,\n", "\tplantedToolName,\n", "plantedToolName"},
	} {
		planted := strings.Replace(src, c.at, c.at+c.planted, 1)
		failures, _ := check(planted, list)
		if len(failures) != 1 || !strings.Contains(failures[0], " "+c.name+" is a new ") ||
			!strings.Contains(failures[0], "toolNames") ||
			!strings.Contains(failures[0], "knowledgeuihost.Tools") ||
			!strings.Contains(failures[0], "contributes.mcp_tools") ||
			!strings.Contains(failures[0], centralListsDoc) {
			t.Errorf("planting %s reports %q, want one failure naming it, the toolNames freeze seam and the doc",
				c.name, failures)
		}
		if failures, _ := check(planted, list+c.name+" #4512\n"); len(failures) != 0 {
			t.Errorf("%s, pending with its PR, still fails once its PR merges: %q", c.name, failures)
		}
	}
}
