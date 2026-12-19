package prompts

import (
	"os"
	"strings"
	"testing"
)

// An assistant side chat's first message is pinned for the three interface languages: a copy, a copy that leaves out a
// running turn, a record, and a conversation with nothing to read. Regenerate with UPDATE_GOLDEN=1 and read the diff.
func TestAssistantAsideGolden(t *testing.T) {
	record := RenderEngineHandoff(EngineHandoff{From: "Codex", To: "Codex", Side: true,
		Recent: []EngineHandoffTurn{{Text: "Who is blocked?", Lines: []EngineHandoffLine{{Kind: EngineHandoffSaid, Text: "The release Agent waits for review."}}}}})
	cases := []struct {
		name string
		a    AssistantAside
	}{
		{"en_forked", AssistantAside{SourceID: "source-main", Language: "en", Parent: "Main chat", Forked: true, Message: "What did the release Agent say?"}},
		{"en_mid_turn", AssistantAside{Language: "en", Parent: "Main chat", Forked: true, MidTurn: true, Message: "What did the release Agent say?"}},
		{"en_record", AssistantAside{Language: "en", Parent: "Main chat", Record: record, Message: "What did the release Agent say?"}},
		{"en_unread", AssistantAside{Language: "en", Message: "What did the release Agent say?"}},
		{"zh_forked", AssistantAside{Language: "zh-Hans", Parent: "主对话", Forked: true, Message: "发布那个 Agent 说了什么？"}},
		{"zh_record", AssistantAside{Language: "zh-Hans", Parent: "主对话", Record: record, Message: "发布那个 Agent 说了什么？"}},
		{"ja_forked", AssistantAside{Language: "ja", Parent: "メインチャット", Forked: true, Message: "リリースの Agent は何と言った？"}},
		{"ja_record", AssistantAside{Language: "ja", Parent: "メインチャット", Record: record, Message: "リリースの Agent は何と言った？"}},
	}
	var b strings.Builder
	for _, c := range cases {
		b.WriteString("===== " + c.name + " =====\n")
		b.WriteString(RenderAssistantAside(c.a))
		b.WriteString("\n")
	}
	got := b.String()
	const path = "testdata/assistant_aside.golden"
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("assistant side chat prompt changed; rerun with UPDATE_GOLDEN=1 and read the diff:\n%s", got)
	}
}

func TestAssistantConversationRelayToolGuidance(t *testing.T) {
	for _, tc := range []struct {
		name string
		text string
	}{
		{"assistant", RenderAssistantClaudeMD(AssistantClaudeMD{})},
		{"space", RenderAssistantSpaceClaudeMD(AssistantSpaceClaudeMD{})},
		{"aside", RenderAssistantAside(AssistantAside{SourceID: "source-main"})},
		{"kept notice", RenderRelayKept(RelayKept{})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, name := range []string{"`conversation_send`", "`persona_tools_search`", "`persona_tool_call`", "`send_message`"} {
				if !strings.Contains(tc.text, name) {
					t.Errorf("relay instructions omit %s", name)
				}
			}
		})
	}
}
