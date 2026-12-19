package extension

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The digest of a fixed manifest without mcp_tools is pinned to its value on origin/main, before the consent slice:
// the appended MCPTools field is omitempty and empty for such a manifest, so every existing digest stays identical.
func TestMCPToolsConsentDigestPinned(t *testing.T) {
	base, err := Parse([]byte(exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	const originMainDigest = "1ca4a05424c3d32168eed93d358d826c0716defa1c2d45640e0faddb8dc7005b"
	if got := Digest(base); got != originMainDigest {
		t.Fatalf("Digest(exampleManifest) = %s, want the origin/main pin %s: an existing digest moved", got, originMainDigest)
	}
	withTools, err := Parse(mcpToolsManifest(t, "example-notes", []map[string]any{mcpTool(nil)}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if Digest(withTools) == originMainDigest {
		t.Fatal("a manifest declaring mcp_tools must carry the tools in its digest")
	}
	if got := mcpToolConsent(withTools); !slices.Equal(got, []string{"examplenotes_find:read"}) {
		t.Fatalf("mcpToolConsent = %v", got)
	}
	agentsAndWrite, err := Parse(mcpToolsManifest(t, "example-notes", []map[string]any{
		mcpTool(func(it map[string]any) { it["agents"] = true }),
		mcpTool(func(it map[string]any) { it["id"], it["access"] = "examplenotes_save", "write" }),
	}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got := mcpToolConsent(agentsAndWrite); !slices.Equal(got, []string{"examplenotes_find:read:agents", "examplenotes_save:write"}) {
		t.Fatalf("mcpToolConsent sorted identities = %v", got)
	}
}

// The install page lists every tool, names the write ones (which act on the owner's behalf and are asked about each
// use) and the tools coding Agents get; the lines are the catalog's exact strings in en, zh-Hans and ja.
func TestMCPToolsExplainLines(t *testing.T) {
	readAgents := mcpTool(func(it map[string]any) {
		it["id"] = "examplenotes_read"
		it["agents"] = true
	})
	write := mcpTool(func(it map[string]any) {
		it["id"] = "examplenotes_write"
		it["access"] = "write"
	})
	m, err := Parse(mcpToolsManifest(t, "example-notes", []map[string]any{readAgents, write}, nil))
	if err != nil {
		t.Fatal(err)
	}
	allNames := []string{"examplenotes_read", "examplenotes_write"}
	writeNames := []string{"examplenotes_write"}
	for _, l := range i18n.Langs {
		lines := ExplainIn(l, m)
		toolIdx := slices.IndexFunc(lines, func(p PermissionLine) bool { return p.Key == "mcp_tools" })
		if toolIdx < 0 {
			t.Fatalf("%s: no mcp_tools line in %+v", l, lines)
		}
		toolLine := lines[toolIdx]
		if toolLine.Title != i18n.T(l, "extension-permissions.mcp_tools_title") {
			t.Errorf("%s: mcp_tools title = %q", l, toolLine.Title)
		}
		sep := i18n.T(l, "extension-permissions.list_separator")
		wantDetail := i18n.T(l, "extension-permissions.mcp_tools_write_detail", i18n.Args{
			"tools":  strings.Join(allNames, sep),
			"writes": strings.Join(writeNames, sep),
		})
		if toolLine.Detail != wantDetail {
			t.Errorf("%s: mcp_tools detail = %q, want the catalog string %q", l, toolLine.Detail, wantDetail)
		}
		if !strings.Contains(toolLine.Detail, "examplenotes_read") || !strings.Contains(toolLine.Detail, "examplenotes_write") {
			t.Errorf("%s: the detail must name both tools: %q", l, toolLine.Detail)
		}
		if strings.Count(toolLine.Detail, "examplenotes_write") < 2 {
			t.Errorf("%s: the write tool must be named among all tools and among the writes: %q", l, toolLine.Detail)
		}
		agentsIdx := slices.IndexFunc(lines, func(p PermissionLine) bool { return p.Key == "mcp_tools_agents" })
		if agentsIdx < 0 {
			t.Fatalf("%s: no mcp_tools_agents line in %+v", l, lines)
		}
		agentsLine := lines[agentsIdx]
		if agentsLine.Title != i18n.T(l, "extension-permissions.mcp_tools_agents_title") {
			t.Errorf("%s: mcp_tools_agents title = %q", l, agentsLine.Title)
		}
		wantAgentsDetail := i18n.T(l, "extension-permissions.mcp_tools_agents_detail",
			i18n.Args{"tools": "examplenotes_read"})
		if agentsLine.Detail != wantAgentsDetail {
			t.Errorf("%s: mcp_tools_agents detail = %q, want %q", l, agentsLine.Detail, wantAgentsDetail)
		}
	}
}

// An upgrade asks again for a new tool, a read turned into a write or a tool opened to Agents; removing a tool,
// turning a write into a read or clearing the Agents flag asks nothing.
func TestMCPToolsAddedAndMorePermissions(t *testing.T) {
	find := mcpTool(nil) // examplenotes_find: read, assistant only
	findWrite := mcpTool(func(it map[string]any) { it["access"] = "write" })
	findAgents := mcpTool(func(it map[string]any) { it["agents"] = true })
	save := mcpTool(func(it map[string]any) { it["id"], it["access"] = "examplenotes_save", "write" })
	parse := func(tools ...map[string]any) *Manifest {
		t.Helper()
		m, err := Parse(mcpToolsManifest(t, "example-notes", tools, nil))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	more := func(old, m *Manifest) bool {
		return MorePermissions(&Extension{Full: old, Record: Record{Granted: old.Permissions}}, m)
	}
	added := func(old, m *Manifest) map[string]PermissionLine {
		out := map[string]PermissionLine{}
		for _, line := range AddedIn(i18n.En, old, m) {
			if strings.HasPrefix(line.Key, "mcp_tools") {
				out[line.Key] = line
			}
		}
		return out
	}

	t.Run("added tool", func(t *testing.T) {
		old, m := parse(find), parse(find, save)
		lines := added(old, m)
		line, ok := lines["mcp_tools"]
		if !ok {
			t.Fatalf("the new tool must be an added line: %+v", lines)
		}
		if line.Title != i18n.T(i18n.En, "extension-permissions.mcp_tools_more_title") {
			t.Errorf("title = %q", line.Title)
		}
		if !strings.Contains(line.Detail, "examplenotes_save") {
			t.Errorf("detail must name the new write tool: %q", line.Detail)
		}
		if lines["mcp_tools_agents"].Key != "" {
			t.Errorf("no tool is newly for Agents: %+v", lines)
		}
		if !more(old, m) {
			t.Error("MorePermissions must be true for an added tool")
		}
	})
	t.Run("read to write", func(t *testing.T) {
		old, m := parse(find), parse(findWrite)
		lines := added(old, m)
		line, ok := lines["mcp_tools"]
		if !ok {
			t.Fatalf("a read turned write must be an added line: %+v", lines)
		}
		if !strings.Contains(line.Detail, "examplenotes_find") ||
			line.Detail != i18n.T(i18n.En, "extension-permissions.mcp_tools_write_detail", i18n.Args{
				"tools": "examplenotes_find", "writes": "examplenotes_find"}) {
			t.Errorf("write widening detail = %q", line.Detail)
		}
		if !more(old, m) {
			t.Error("MorePermissions must be true for read->write")
		}
	})
	t.Run("agents false to true", func(t *testing.T) {
		old, m := parse(find), parse(findAgents)
		lines := added(old, m)
		if _, ok := lines["mcp_tools"]; ok {
			t.Errorf("the tool itself did not widen: %+v", lines["mcp_tools"])
		}
		line, ok := lines["mcp_tools_agents"]
		if !ok {
			t.Fatalf("opening a tool to Agents must be an added line: %+v", lines)
		}
		if line.Title != i18n.T(i18n.En, "extension-permissions.mcp_tools_agents_more_title") ||
			line.Detail != i18n.T(i18n.En, "extension-permissions.mcp_tools_agents_detail",
				i18n.Args{"tools": "examplenotes_find"}) {
			t.Errorf("agents line = %+v", line)
		}
		if !more(old, m) {
			t.Error("MorePermissions must be true for agents false->true")
		}
	})
	t.Run("removed tool", func(t *testing.T) {
		old, m := parse(find, save), parse(find)
		if lines := added(old, m); len(lines) != 0 {
			t.Errorf("removing a tool asks nothing: %+v", lines)
		}
		if more(old, m) {
			t.Error("MorePermissions must be false for a removed tool")
		}
	})
	t.Run("write to read", func(t *testing.T) {
		old, m := parse(findWrite), parse(find)
		if lines := added(old, m); len(lines) != 0 {
			t.Errorf("turning a write into a read asks nothing: %+v", lines)
		}
		if more(old, m) {
			t.Error("MorePermissions must be false for write->read")
		}
	})
	t.Run("agents true to false", func(t *testing.T) {
		old, m := parse(findAgents), parse(find)
		if lines := added(old, m); len(lines) != 0 {
			t.Errorf("clearing the Agents flag asks nothing: %+v", lines)
		}
		if more(old, m) {
			t.Error("MorePermissions must be false for agents true->false")
		}
	})
}

func TestMCPToolFamily(t *testing.T) {
	for _, c := range []struct{ name, want string }{
		{"kb_search", "kb_"},
		{"ask_user", "ask_"},
		{"ask_user_withdraw", "ask_"},
		{"kbtools_find", "kbtools_"},
		{"solo", "solo_"},
	} {
		if got := MCPToolFamily(c.name); got != c.want {
			t.Errorf("MCPToolFamily(%q) = %q, want %q", c.name, got, c.want)
		}
	}
}

// At preview the registry refuses an exact reserved name and every name in a reserved family, in English, while a
// different family of the same prefix letters is accepted.
func TestMCPToolsReservedFamiliesPreview(t *testing.T) {
	ctx := context.Background()
	previewPackage := func(t *testing.T, r *Registry, extID, toolID string) (*Preview, error) {
		t.Helper()
		dir := t.TempDir()
		writePackage(t, dir, func(m map[string]any) {
			m["id"] = extID
			m["contributes"] = map[string]any{"mcp_tools": []any{
				mcpTool(func(it map[string]any) { it["id"] = toolID }),
			}}
		})
		return r.Preview(ctx, "dir:"+dir, "")
	}

	t.Run("exact reserved name refused", func(t *testing.T) {
		r, _, _ := newTestRegistry(t)
		r.Reserve("mcp_tools", "kb_search")
		_, err := previewPackage(t, r, "kb", "kb_search")
		if err == nil {
			t.Fatal("kb/kb_search must be refused: the name is reserved")
		}
		if !strings.Contains(err.Error(), `starts like the hub's own tools`) ||
			!strings.Contains(err.Error(), `"kb_search"`) {
			t.Fatalf("want the English family/reserved refusal naming kb_search, got: %v", err)
		}
	})
	t.Run("reserved family refused", func(t *testing.T) {
		r, _, _ := newTestRegistry(t)
		r.Reserve("mcp_tools", "kb_search")
		_, err := previewPackage(t, r, "kb", "kb_newthing")
		want := `mcp_tools: "kb_newthing" starts like the hub's own tools (kb_search)`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q, got: %v", want, err)
		}
	})
	t.Run("free family accepted", func(t *testing.T) {
		r, _, _ := newTestRegistry(t)
		r.Reserve("mcp_tools", "kb_search")
		pv, err := previewPackage(t, r, "kbtools", "kbtools_find")
		if err != nil {
			t.Fatalf("kbtools/kbtools_find is a free family and must preview: %v", err)
		}
		if !slices.ContainsFunc(pv.Permissions, func(line PermissionLine) bool {
			return line.Key == "mcp_tools" && strings.Contains(line.Detail, "kbtools_find")
		}) {
			t.Fatalf("the preview must list kbtools_find: %+v", pv.Permissions)
		}
	})
}

// Agent eligibility is the effective rule agents && access == read, not the raw Agents flag. A write tool may
// declare agents:true (the manifest accepts it and the digest keeps the flag), but the install text must not claim
// that coding Agents receive a write tool; and a write->read change that leaves agents:true on widens what Agents
// get and must ask again. This pins the GPT-verifier blocking finding on #22757.
func TestMCPToolsAgentEligibility(t *testing.T) {
	parse := func(tools ...map[string]any) *Manifest {
		t.Helper()
		m, err := Parse(mcpToolsManifest(t, "example-notes", tools, nil))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	readAgents := mcpTool(func(it map[string]any) {
		it["id"] = "examplenotes_read"
		it["agents"] = true
	})
	writeAgents := mcpTool(func(it map[string]any) {
		it["id"] = "examplenotes_save"
		it["access"] = "write"
		it["agents"] = true
	})
	writeOnlyAgents := mcpTool(func(it map[string]any) {
		it["id"] = "examplenotes_buy"
		it["access"] = "write"
		it["agents"] = true
	})

	t.Run("predicate", func(t *testing.T) {
		for _, c := range []struct {
			name string
			tool MCPToolItem
			want bool
		}{
			{"read with agents", MCPToolItem{ID: "examplenotes_read", Access: wire.MCPToolAccessRead, Agents: true}, true},
			{"read without agents", MCPToolItem{ID: "examplenotes_find", Access: wire.MCPToolAccessRead}, false},
			{"write with agents", MCPToolItem{ID: "examplenotes_save", Access: wire.MCPToolAccessWrite, Agents: true}, false},
			{"write without agents", MCPToolItem{ID: "examplenotes_save", Access: wire.MCPToolAccessWrite}, false},
		} {
			if got := mcpToolReachesAgents(c.tool); got != c.want {
				t.Errorf("%s: mcpToolReachesAgents = %v, want %v", c.name, got, c.want)
			}
		}
	})

	t.Run("install display excludes write tools from the Agents line", func(t *testing.T) {
		m := parse(readAgents, writeAgents)
		// The digest still binds the declared flag on the write tool; eligibility is a separate, effective rule.
		if got := mcpToolConsent(m); !slices.Equal(got, []string{
			"examplenotes_read:read:agents", "examplenotes_save:write:agents",
		}) {
			t.Fatalf("mcpToolConsent = %v", got)
		}
		for _, l := range i18n.Langs {
			lines := ExplainIn(l, m)
			agentsIdx := slices.IndexFunc(lines, func(p PermissionLine) bool { return p.Key == "mcp_tools_agents" })
			if agentsIdx < 0 {
				t.Fatalf("%s: the read+agents tool must still produce the Agents line: %+v", l, lines)
			}
			agentsDetail := lines[agentsIdx].Detail
			if !strings.Contains(agentsDetail, "examplenotes_read") {
				t.Errorf("%s: Agents line must name the read tool: %q", l, agentsDetail)
			}
			if strings.Contains(agentsDetail, "examplenotes_save") {
				t.Errorf("%s: Agents line must not name the write+agents tool: %q", l, agentsDetail)
			}
			toolIdx := slices.IndexFunc(lines, func(p PermissionLine) bool { return p.Key == "mcp_tools" })
			if toolIdx < 0 {
				t.Fatalf("%s: missing mcp_tools line: %+v", l, lines)
			}
			toolDetail := lines[toolIdx].Detail
			if !strings.Contains(toolDetail, "examplenotes_read") || !strings.Contains(toolDetail, "examplenotes_save") {
				t.Errorf("%s: the main tools line must name both tools: %q", l, toolDetail)
			}
		}

		// A manifest whose only agents-flagged tool is a write has no Agents line at all: nothing is Agent-eligible.
		writeOnly := parse(writeOnlyAgents)
		if got := mcpToolConsent(writeOnly); !slices.Equal(got, []string{"examplenotes_buy:write:agents"}) {
			t.Fatalf("write-only consent = %v", got)
		}
		for _, l := range i18n.Langs {
			for _, line := range ExplainIn(l, writeOnly) {
				if line.Key == "mcp_tools_agents" {
					t.Errorf("%s: a write-only agents flag must not produce an Agents line: %+v", l, line)
				}
			}
			if slices.IndexFunc(ExplainIn(l, writeOnly), func(p PermissionLine) bool { return p.Key == "mcp_tools" }) < 0 {
				t.Errorf("%s: the write tool must still appear on the main tools line", l)
			}
		}
	})

	t.Run("write to read with agents stays on opens Agent eligibility", func(t *testing.T) {
		old := parse(mcpTool(func(it map[string]any) {
			it["id"] = "examplenotes_x"
			it["access"] = "write"
			it["agents"] = true
		}))
		m := parse(mcpTool(func(it map[string]any) {
			it["id"] = "examplenotes_x"
			it["access"] = "read"
			it["agents"] = true
		}))
		addedAgents := newAgentMCPTools(old, m)
		if len(addedAgents) != 1 || string(addedAgents[0].ID) != "examplenotes_x" {
			t.Fatalf("write->read with agents:true must be newly Agent-eligible: %+v", addedAgents)
		}
		var agentsLine *PermissionLine
		for _, line := range AddedIn(i18n.En, old, m) {
			if line.Key == "mcp_tools_agents" {
				agentsLine = &line
			}
			if line.Key == "mcp_tools" {
				t.Errorf("write->read is not an assistant-side widening: %+v", line)
			}
		}
		if agentsLine == nil {
			t.Fatal("the write->read+agents upgrade must add an mcp_tools_agents line")
		}
		if agentsLine.Title != i18n.T(i18n.En, "extension-permissions.mcp_tools_agents_more_title") {
			t.Errorf("agents more title = %q", agentsLine.Title)
		}
		if !strings.Contains(agentsLine.Detail, "examplenotes_x") {
			t.Errorf("agents added detail must name examplenotes_x: %q", agentsLine.Detail)
		}
		if !MorePermissions(&Extension{Full: old, Record: Record{Granted: old.Permissions}}, m) {
			t.Error("MorePermissions must be true when write->read with agents:true opens Agent eligibility")
		}
	})

	t.Run("read to write with agents stays on does not add an Agents line", func(t *testing.T) {
		old := parse(mcpTool(func(it map[string]any) {
			it["id"] = "examplenotes_x"
			it["access"] = "read"
			it["agents"] = true
		}))
		m := parse(mcpTool(func(it map[string]any) {
			it["id"] = "examplenotes_x"
			it["access"] = "write"
			it["agents"] = true
		}))
		if got := newAgentMCPTools(old, m); len(got) != 0 {
			t.Errorf("read->write with agents:true must not be a new Agent tool: %+v", got)
		}
		for _, line := range AddedIn(i18n.En, old, m) {
			if line.Key == "mcp_tools_agents" {
				t.Errorf("read->write must not add an Agents line: %+v", line)
			}
		}
	})
}
