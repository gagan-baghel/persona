package tooltelemetry

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func TestPassiveSessionTools(t *testing.T) {
	store := testDatabase(t)
	c := New("owner", func() Database { return store }, t.Errorf)
	stop := c.Start()
	now := time.Now()
	use := func(id, name, input string) proto.Item {
		return proto.Item{Role: "assistant", Kind: proto.KindToolUse, ToolName: name, ToolUseID: id, TS: now, ToolInput: json.RawMessage(input)}
	}
	old := use("stale", "Bash", "{}")
	old.TS = now.Add(-time.Hour)
	claude := assistantwire.SessionItems{SessionID: "claude-session", Items: []proto.Item{
		old,
		use("1", "mcp__example__lookup", `{"query":"private input"}`),
		use("2", "mcp__persona__ask_user", "{}"),
		use("3", "Skill", `{"skill":"review"}`),
		use("4", "Read", `{"file_path":"C:\\project\\skills\\review\\SKILL.md"}`),
		use("5", "Read", `{"file_path":"other/example.txt"}`),
		use("6", "unlisted", "{}"),
	}}
	data, err := json.Marshal(claude)
	if err != nil {
		t.Fatal(err)
	}
	claudeSource := func(string) (assistantwire.CLIEngine, toolfold.Scene) {
		return assistantwire.CLIClaude, toolfold.SceneMain
	}
	c.ObserveSessionItems("machine", data, assistantwire.SessionItems{}, claudeSource)
	c.ObserveSessionItems("machine", nil, claude, claudeSource) // Replay the same calls from a settled page.
	c.ObserveSessionItems("machine", nil, assistantwire.SessionItems{SessionID: "codex-session", Items: []proto.Item{
		use("1", "Bash", "{}"), use("patch-0", "Edit", "{}"), use("patch-1", "Edit", "{}"), use("web", "WebFetch", "{}"),
	}}, func(string) (assistantwire.CLIEngine, toolfold.Scene) {
		return assistantwire.CLICodex, toolfold.SceneAgent
	})
	c.ObserveSessionItems("machine", nil, assistantwire.SessionItems{SessionID: "agy-session", Items: []proto.Item{
		use("1", "Bash", "{}"), use("2", "view_file", `{"path":"skills/review/SKILL.md"}`),
		use("3", "call_mcp_tool", `{"ServerName":"example","ToolName":"lookup","Arguments":{"query":"private input"}}`),
	}}, func(string) (assistantwire.CLIEngine, toolfold.Scene) {
		return assistantwire.CLIAgy, toolfold.SceneOrdinary
	})
	stop()
	storeCtx := db.Background(t.Context())
	check := func(scene, kind, name string, count int64) {
		t.Helper()
		got := int64(0)
		err := store.Transaction(storeCtx, func(tx pgx.Tx) error {
			return tx.QueryRow(storeCtx, `SELECT coalesce(sum(calls_total), 0) FROM capability_usage_daily
				WHERE manager_id = 'owner' AND scene = $1 AND kind = $2 AND name = $3`, scene, kind, name).Scan(&got)
		})
		if err != nil || got != count {
			t.Errorf("%s %s %s: got %d, %v, want %d", scene, kind, name, got, err, count)
		}
	}
	check("main", "mcp_server", "example", 1)
	check("main", "mcp_server", "persona", 0)
	check("main", "skill", "review", 2)
	check("main", "cli_tool", "Read", 1)
	check("main", "cli_tool", "Bash", 0)
	check("main", "cli_tool", "unlisted", 0)
	check("agent", "cli_tool", "exec_command", 1)
	check("agent", "cli_tool", "apply_patch", 1)
	check("agent", "cli_tool", "web_search", 1)
	check("ordinary", "skill", "review", 1)
	check("ordinary", "cli_tool", "run_command", 1)
	check("ordinary", "mcp_server", "example", 1)
}

func TestPassiveToolNames(t *testing.T) {
	for _, tc := range []struct {
		tool, input string
		kind        assistantwire.CapabilityUsageKind
		name        string
	}{
		{"mcp__persona__tool", `{}`, "", ""},
		{"mcp__lookup__", `{}`, "", ""},
		{"mcp__example__tool", `{}`, assistantwire.CapabilityMCPServer, "example"},
		{"Skill", `{"skill":"a/b"}`, "", ""},
		{"Read", `{"file_path":"/repo/not-skills/a/SKILL.md"}`, assistantwire.CapabilityCLITool, "Read"},
		{"Read", `{"file_path":"skills/example/SKILL.md"}`, assistantwire.CapabilitySkill, "example"},
	} {
		kind, name, _ := observedTool(assistantwire.CLIClaude, assistantwire.CLIBuiltins(assistantwire.CLIClaude),
			proto.Item{ToolName: tc.tool, ToolInput: json.RawMessage(tc.input)})
		if kind != tc.kind || name != tc.name {
			t.Errorf("%s %s: got %s %s, want %s %s", tc.tool, tc.input, kind, name, tc.kind, tc.name)
		}
	}
}
