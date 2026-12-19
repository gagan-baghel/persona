package transcript

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Each kind of the app-server's ThreadItems the chat shows becomes the rollout item the transcript reader knows: the
// user's words and images, the answer, its reasoning, a command (without the login shell around it) with its output and
// exit code, a file change, an MCP call, a web search, an image looked at or made, a compaction. Kinds the chat does not
// show, and items still running, are left out.
func TestCodexRolloutItemsReadAsARollout(t *testing.T) {
	parse := func(kind, raw string) []proto.Item {
		t.Helper()
		item := ProjectCodexAppItem(kind, []byte(raw), false)
		if item == nil {
			return nil
		}
		line, _ := json.Marshal(map[string]any{"timestamp": "2026-11-01T00:00:00Z", "type": "event_msg",
			"payload": map[string]any{"type": "item_completed", "item": item}})
		var m Meta
		return ParseLine(0, line, &m)
	}
	user := parse("userMessage", `{"type":"userMessage","id":"u1","content":[{"type":"text","text":"fix the export","text_elements":[]},{"type":"localImage","path":"/tmp/shot.png"}]}`)
	if len(user) != 1 || user[0].Role != "user" || !strings.Contains(user[0].Text, "fix the export") || !strings.Contains(user[0].Text, "/tmp/shot.png") {
		t.Fatalf("user = %+v", user)
	}
	answer := parse("agentMessage", `{"type":"agentMessage","id":"a1","text":"Done: the CSV is UTF-8 now.","phase":"final_answer"}`)
	if len(answer) != 1 || answer[0].Role != "assistant" || answer[0].Kind != proto.KindText || answer[0].Text != "Done: the CSV is UTF-8 now." {
		t.Fatalf("answer = %+v", answer)
	}
	if note := parse("agentMessage", `{"type":"agentMessage","id":"a2","text":"Looking at the writer.","phase":"commentary"}`); len(note) != 1 || note[0].Kind != proto.KindText || !note[0].Narration {
		t.Fatalf("commentary = %+v", note)
	}
	if r := parse("reasoning", `{"type":"reasoning","id":"r1","summary":["Check the encoder"],"content":[]}`); len(r) != 1 || r[0].Kind != proto.KindThinking {
		t.Fatalf("reasoning = %+v", r)
	}
	cmd := parse("commandExecution", `{"type":"commandExecution","id":"c1","command":"/bin/bash -lc 'go test ./...'","cwd":"/w","status":"failed","aggregatedOutput":"FAIL x","exitCode":1,"durationMs":1500}`)
	if len(cmd) != 2 || cmd[0].ToolName != "Bash" || !strings.Contains(string(cmd[0].ToolInput), `"go test ./..."`) ||
		strings.Contains(string(cmd[0].ToolInput), "bash") || !cmd[1].IsError || cmd[1].Outcome == nil || cmd[1].Outcome.DurationMS == nil || *cmd[1].Outcome.DurationMS != 1500 {
		t.Fatalf("command = %+v", cmd)
	}
	if running := parse("commandExecution", `{"type":"commandExecution","id":"c2","command":"sleep 9","status":"inProgress"}`); running != nil {
		t.Fatalf("a running command = %+v", running)
	}
	edit := parse("fileChange", `{"type":"fileChange","id":"f1","status":"completed","changes":[{"path":"/w/a.go","kind":{"type":"update","move_path":null},"diff":"@@ -1 +1 @@\n-a\n+b\n"}]}`)
	if len(edit) != 2 || edit[0].ToolName != "Edit" || !strings.Contains(string(edit[0].ToolInput), "/w/a.go") || edit[1].Text != "update /w/a.go" {
		t.Fatalf("file change = %+v", edit)
	}
	mcp := parse("mcpToolCall", `{"type":"mcpToolCall","id":"m1","server":"docs","tool":"search","status":"completed","arguments":{"q":"csv"},"result":{"content":[{"type":"text","text":"3 hits"},{"type":"image","data":"iVBORw0KGgo=","mimeType":"image/png"}],"isError":false},"error":null}`)
	if len(mcp) != 3 || mcp[0].ToolName != "mcp__docs__search" || mcp[1].Text != "3 hits" ||
		mcp[2].Image == nil || mcp[2].Image.Data != "iVBORw0KGgo=" || mcp[2].Image.Mime != "image/png" {
		t.Fatalf("mcp = %+v", mcp)
	}
	web := parse("webSearch", `{"type":"webSearch","id":"w1","query":"utf-8 bom csv","action":{"type":"search","url":""},"results":[{"title":"BOM","url":"https://example.com/bom","domain":"example.com","snippet":"…"}]}`)
	if len(web) != 2 || !strings.Contains(string(web[0].ToolInput), "utf-8 bom csv") || !strings.Contains(web[1].Text, "https://example.com/bom") {
		t.Fatalf("web search = %+v", web)
	}
	if img := parse("imageView", `{"type":"imageView","id":"i1","path":"/tmp/shot.png"}`); len(img) != 2 || img[0].ToolName != "Read" {
		t.Fatalf("image = %+v", img)
	}
	if made := parse("imageGeneration", `{"type":"imageGeneration","id":"g1","status":"completed","savedPath":"/tmp/made.png","revisedPrompt":"a cat"}`); len(made) != 2 || !strings.Contains(string(made[0].ToolInput), "/tmp/made.png") {
		t.Fatalf("image made = %+v", made)
	}
	if c := parse("contextCompaction", `{"type":"contextCompaction","id":"k1"}`); len(c) != 1 || c[0].Kind != proto.KindNotice {
		t.Fatalf("compaction = %+v", c)
	}
	for _, kind := range []string{"sleep", "somethingNew"} {
		if item := ProjectCodexAppItem(kind, []byte(`{"type":"`+kind+`","id":"x"}`), false); item != nil {
			t.Errorf("%s = %v, want left out", kind, item)
		}
	}
}

func TestCodexRolloutCollaborationAndPlanItems(t *testing.T) {
	for _, tc := range []struct{ kind, raw, want string }{
		{"collabAgentToolCall", `{"id":"c1","tool":"wait","status":"completed","senderThreadId":"parent","receiverThreadIds":["child"],"receiverAgents":[],"agentsStates":{"child":{"status":"running"}}}`, `{"id":"c1","type":"CollabAgentToolCall","tool":"wait","status":"completed","sender_thread_id":"parent","receiver_thread_ids":["child"],"receiver_agents":[],"agents_states":{"child":{"status":"running"}}}`},
		{"subAgentActivity", `{"id":"s1","kind":"started","agentThreadId":"child","agentPath":"/review","model":"example-model","reasoningEffort":"high"}`, `{"id":"s1","type":"SubAgentActivity","kind":"started","agent_thread_id":"child","agent_path":"/review","model":"example-model","reasoning_effort":"high"}`},
		{"plan", `{"id":"p1","text":"Inspect then fix"}`, `{"id":"p1","type":"Plan","text":"Inspect then fix"}`},
	} {
		var want map[string]any
		if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
			t.Fatal(err)
		}
		if got := ProjectCodexAppItem(tc.kind, []byte(tc.raw), false); !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v, want %#v", tc.kind, got, want)
		}
	}
}

func TestCodexAppHistoryKeepsAsyncQuestionFields(t *testing.T) {
	item := ProjectCodexAppItem("agentMessage", []byte(`{"id":"example-ask","text":"Choose a color","delivery":"async","questions":[{"title":"Choose a color","options":["Blue","Green"]}]}`), true)
	if item["delivery"] != "async" || item["questions"] == nil || item["timestamp_recorded"] != true {
		t.Fatalf("history conversion lost the structured question: %+v", item)
	}
	withoutTime := ProjectCodexAppItem("agentMessage", []byte(`{"id":"example-ask","delivery":"async","questions":[{"title":"Choose a color"}]}`), false)
	if _, ok := withoutTime["timestamp_recorded"]; ok {
		t.Fatalf("inherited display time was marked as recorded: %+v", withoutTime)
	}
}

// The App's command line loses the login shell around it as a rollout's argv does, the command unquoted as a POSIX shell
// would; a command line that is not one shell word after the flag is kept whole.
func TestCodexShellArgv(t *testing.T) {
	for in, want := range map[string]string{
		`/bin/bash -lc 'git status'`:              `git status`,
		`/bin/zsh -lc 'echo '\''hi'\'''`:          `echo 'hi'`,
		`bash -c "ls -la"`:                        `ls -la`,
		`/bin/bash -lc "echo \"\$HOME\" 'x'"`:     `echo "$HOME" 'x'`,
		`/bin/bash -lc 'printf '\''a\nb'\'''`:     `printf 'a\nb'`,
		"/bin/bash -lc \"cat <<'EOF'\nhi\nEOF\"":  "cat <<'EOF'\nhi\nEOF",
		`/bin/bash -lc 'echo $HOME '"'a' "'$PWD'`: `echo $HOME 'a' $PWD`,
		`git status`:                         `git status`,
		`/usr/bin/env python3 -c 'print(1)'`: `/usr/bin/env python3 -c 'print(1)'`,
		`/bin/bash -lc 'unterminated`:        `/bin/bash -lc 'unterminated`,
		`/bin/bash -lc 'two' words`:          `/bin/bash -lc 'two' words`,
		`/usr/bin/python3 -c 'print(1)'`:     `/usr/bin/python3 -c 'print(1)'`,
		`ssh -c aes256-ctr`:                  `ssh -c aes256-ctr`,
		`/opt/homebrew/bin/fish -c 'ls'`:     `ls`,
	} {
		argv := codexShellArgv(in)
		if got := argv[len(argv)-1]; got != want {
			t.Errorf("codexShellArgv(%q) = %q, want last %q", in, argv, want)
		}
	}
}
