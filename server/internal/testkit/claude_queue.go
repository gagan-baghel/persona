package testkit

import (
	"encoding/json"
	"strings"
	"testing"
)

// A Claude Code screen with a message queued, as 2.1.319 draws it (#6088; the words made up).
const ClaudeQueuedScreen = `⏺ Bash(go test ./...)
  ⎿  Running…

✻ Waddling… (12s · ↓ 120 tokens)

❯ Also run the linter at the end.   ctrl+x ctrl+s to send now
────────────────────────────────────────
  Press up to edit queued messages · esc to interrupt`

// The same as 2.1.311 draws it in a herdr pane (#2467, read off a real one): the hint names ctrl+enter, on the line
// under the message.
const ClaudeQueuedScreenCtrlEnter = `  Running build.sh in the foreground · 10s
  ⎿  $ ./build.sh (10s)
     (ctrl+b to run in background)

❯ Also say the word pineapple at the end.
  ctrl+enter to send now

· Tinkering… (13s · ↓ 286 tokens)

─────────────────────────────────────────────────────────────────────────────────
❯ Press up to edit queued messages
─────────────────────────────────────────────────────────────────────────────────
  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt`

// A Claude Code that labels the hint under its message "Queued ·" (2.1.326; testdata has one read off a herdr pane), as
// one drew it fullscreen in a 93×21 terminal (2026-11-17, from the report): the node refused it as unrecognized and
// pressed nothing.
const ClaudeQueuedScreenQueuedLabel = `❯ 为啥要重建 es?
  ⎿  Queued · ctrl+enter to send now
· Waddling… (20m 25s · ↓ 76.8k tokens)
────────
❯ Press up to edit queued messages
────────
  Opus 5.5 (xhigh) … $17.32
  ⏵⏵ bypass permissions on (shift+tab to cycle) · esc to interrupt`

// A Claude Code whose send-now names keys a terminal can't press (made up: cmd is the Mac's command key).
const ClaudeQueuedScreenOtherKeys = `❯ Also run the linter at the end.
  cmd+enter to send now

✻ Waddling… (12s · ↓ 120 tokens)
────────────────────────────────────────
❯ Press up to edit queued messages`

// A message queued with no send-now hint beside it at all.
const ClaudeQueuedScreenNoHint = `❯ Also run the linter at the end.

✻ Waddling… (12s · ↓ 120 tokens)
────────────────────────────────────────
❯ Press up to edit queued messages`

const ClaudeIdleScreen = `⏺ All tests pass.

❯
────────────────────────────────────────
  ? for shortcuts`

// BusyClaude simulates a CLI that stays busy until interrupted and logs each input to ~/stdin.jsonl.
func BusyClaude(version string) string {
	return `log="$HOME/stdin.jsonl"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$log"
  case "$line" in
  *'"type":"control_request"'*)
    id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
    case "$line" in
      *'"subtype":"interrupt"'*) echo '{"type":"result","subtype":"success","result":"Interrupted"}' ;;
    esac
    printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s"}}\n' "$id" ;;
  *'"type":"user"'*)
    if [ ! -f "$HOME/answering" ]; then
      : > "$HOME/answering"
      echo '{"type":"system","subtype":"init","claude_code_version":"` + version + `"}'
      echo '{"type":"stream_event","event":{"type":"message_start","message":{}}}'
    fi ;;
  esac
done
`
}

// LifecycleClaude is BusyClaude saying, as Claude Code 2.1.322 does, that it started each user message it is given
// (command_lifecycle started, after its init and before the turn's first request): the first opens its turn, and the
// ones after join that turn.
func LifecycleClaude(version string) string {
	started := `uuid=$(printf '%s' "$line" | sed -n 's/.*"uuid":"\([^"]*\)".*/\1/p')
      printf '{"type":"command_lifecycle","command_uuid":"%s","state":"started"}\n' "$uuid"
`
	script := strings.Replace(BusyClaude(version), `
      echo '{"type":"stream_event"`, "\n      "+started+`      echo '{"type":"stream_event"`, 1)
	return strings.Replace(script, `
    fi ;;`, `
    else
      `+started+`    fi ;;`, 1)
}

// CheckClaudeImageInput checks the order of the interjection note, attachment and caption.
func CheckClaudeImageInput(t *testing.T, log, captionText string) {
	t.Helper()
	for _, line := range strings.Split(log, "\n") {
		var input struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct{ Type, Text string }
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &input) != nil || input.Type != "user" {
			continue
		}
		note, image, caption := -1, -1, -1
		for i, b := range input.Message.Content {
			if strings.Contains(b.Text, `title="插话"`) {
				note = i
			}
			if b.Type == "image" {
				image = i
			}
			if b.Text == captionText {
				caption = i
			}
		}
		if caption >= 0 {
			if note < 0 || note >= image || image >= caption {
				t.Fatalf("model input order note/image/caption = %d/%d/%d", note, image, caption)
			}
			return
		}
	}
	t.Fatal("image interjection was not written to the model")
}

// CheckClaudeBackground requires the foreground work to move after the message arrives.
func CheckClaudeBackground(t *testing.T, after string) {
	t.Helper()
	msg, bg := strings.Index(after, `"second"`), strings.Index(after, `"subtype":"background_tasks"`)
	if msg < 0 || bg < 0 || bg < msg {
		t.Fatalf("want the message, then background_tasks:\n%s", after)
	}
	if !strings.Contains(after, `title=\"插话\"`) {
		t.Fatalf("the message does not say it came mid-turn:\n%s", after)
	}
}

// CheckClaudeFollowUp checks one follow-up on a CLI without backgrounding.
func CheckClaudeFollowUp(t *testing.T, after string, interrupt bool) {
	t.Helper()
	stop := strings.Index(after, `"subtype":"interrupt"`)
	if (stop >= 0) != interrupt || stop >= strings.Index(after, `"second"`) || strings.Count(after, `"second"`) != 1 {
		t.Fatalf("incorrect interrupt or delivery order: %s", after)
	}
	if strings.Contains(after, "background_tasks") || strings.Contains(after, "已经转到后台") {
		t.Fatalf("moved work to the background:\n%s", after)
	}
	if !strings.Contains(after, `title=\"插话\"`) || !strings.Contains(after, "在调用下一个工具之前，先用一句话回应用户") {
		t.Fatalf("the mid-turn message carries no note:\n%s", after)
	}
}
