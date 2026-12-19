package prompts

import (
	"strings"
	"testing"
)

// The assistant's name replaces "Persona" wherever a prompt names the assistant itself, and only there; with no name
// (or the default's own) every prompt is what it was. Product and protocol names (the Persona App, Persona tools,
// <persona-context>, the main conversation) stay.
func TestAssistantNameReplacesSelfIdentity(t *testing.T) {
	cases := []struct {
		family string
		render func(name string) string
		was    []string // with no name
		is     []string // with the name "Nova"
		stays  []string // with the name, still there
	}{
		{"claude_md", func(n string) string { return RenderAssistantClaudeMD(AssistantClaudeMD{Owner: "Alex", Assistant: n}) },
			[]string{"# Persona 助手", "私人 AI 助手 **Persona**。"}, []string{"# Nova 助手", "私人 AI 助手 **Nova**。"},
			[]string{"Persona App", "`<persona-context>`是 Persona 附上的"}},
		{"space_claude_md", func(n string) string {
			return RenderAssistantSpaceClaudeMD(AssistantSpaceClaudeMD{Owner: "Alex", Title: "Trips", Assistant: n})
		}, []string{"# Persona 空间：Trips", "在 Persona「Trips」空间里的助手"}, []string{"# Nova 空间：Trips", "在 Nova「Trips」空间里的助手"},
			[]string{"本文件由 Persona 生成"}},
		{"health_claude_md", func(n string) string {
			return RenderAssistantHealthClaudeMD(AssistantHealthClaudeMD{Owner: "Alex", Assistant: n})
		}, []string{"# Persona 健康", "健康助手，Persona 的「健康」空间"}, []string{"# Nova 健康", "健康助手，Nova 的「健康」空间"},
			[]string{"Persona App"}},
		{"guest_claude_md", func(n string) string {
			return RenderAssistantGuestClaudeMD(AssistantGuestClaudeMD{Owner: "Alex", Assistant: n})
		}, []string{"# Persona 访客对话", "Persona 替 Alex 处理"}, []string{"# Nova 访客对话", "Nova 替 Alex 处理"}, nil},
		{"voice/instructions", func(n string) string {
			return RenderVoiceInstructions(VoiceInstructions{Lang: "en", Owner: "Alex", Tools: "all", Assistant: n})
		}, []string{"You are Persona, Alex's personal assistant"}, []string{"You are Nova, Alex's personal assistant"},
			[]string{"the Persona main conversation"}},
		{"voice/instructions ja", func(n string) string {
			return RenderVoiceInstructions(VoiceInstructions{Lang: "ja", Owner: "Alex", Assistant: n})
		}, []string{"あなたは Persona、Alexの個人アシスタント"}, []string{"あなたは Nova、Alexの個人アシスタント"}, nil},
		{"voice/instructions zh", func(n string) string {
			return RenderVoiceInstructions(VoiceInstructions{Lang: "zh-Hans", Owner: "Alex", Assistant: n})
		}, []string{"你是 Persona，Alex的私人助手"}, []string{"你是 Nova，Alex的私人助手"}, nil},
		{"voice/meeting", func(n string) string {
			return RenderVoiceMeeting(VoiceMeeting{Lang: "en", Owner: "Alex", Continuous: true, Assistant: n,
				Recent: []VoiceLine{{Role: "user", Text: "q"}, {Role: "assistant", Text: "a"}}})
		}, []string{"You are Persona, Alex's assistant", "calls you by name (Persona)", "Persona: a"},
			[]string{"You are Nova, Alex's assistant", "calls you by name (Nova)", "Nova: a"}, nil},
		{"voice/meeting zh", func(n string) string {
			return RenderVoiceMeeting(VoiceMeeting{Lang: "zh-Hans", Owner: "Alex", Continuous: true, Assistant: n})
		}, []string{"你是 Persona，Alex的助手", "叫你的名字（Persona）"}, []string{"你是 Nova，Alex的助手", "叫你的名字（Nova）"}, nil},
		{"voice/read_aloud", func(n string) string {
			return RenderVoiceReadAloud(VoiceReadAloud{Lang: "ja", Owner: "Alex", Assistant: n})
		}, []string{"あなたは Persona の声で"}, []string{"あなたは Nova の声で"}, nil},
		{"meeting/room_claude", func(n string) string {
			return RenderMeetingRoomClaudeMD(MeetingRoomClaudeMD{Owner: "Alex", Language: "en", Assistant: n})
		}, []string{"# Persona in a meeting\n\nYou are Persona, the assistant of Alex"},
			[]string{"# Nova in a meeting\n\nYou are Nova, the assistant of Alex"}, nil},
		{"meeting/answer", func(n string) string {
			return RenderMeetingAnswer(MeetingAnswer{Owner: "Alex", Today: "2026-12-10", Language: "en", Assistant: n})
		}, []string{"You are Persona, the assistant of Alex", "addressed to Persona or to Alex"},
			[]string{"You are Nova, the assistant of Alex", "addressed to Nova or to Alex"}, nil},
		{"channel/message", func(n string) string {
			return RenderChannelMessage(ChannelMessage{Persona: true, Name: "WeChat", Language: "English", Text: "hi", Assistant: n})
		}, []string{"private message to the Persona bot on WeChat"}, []string{"private message to the Nova bot on WeChat"}, nil},
		{"channel/mention_message", func(n string) string {
			return RenderChannelMessage(ChannelMessage{Persona: true, Public: true, Name: "Lark", Text: "hi", Assistant: n})
		}, []string{"通过Lark呼叫 Persona。"}, []string{"通过Lark呼叫 Nova。"}, nil},
		{"bot/message", func(n string) string {
			return RenderBotMessage(BotMessage{Persona: true, Language: "日本語", Text: "hi", Assistant: n})
		}, []string{"Lark の個別チャットで Persona ボットに"}, []string{"Lark の個別チャットで Nova ボットに"}, nil},
	}
	for _, c := range cases {
		t.Run(c.family, func(t *testing.T) {
			was, named := c.render(""), c.render("Nova")
			if c.render("Persona") != was {
				t.Error("the default's own name does not render the prompt as it was")
			}
			for _, s := range c.was {
				if !strings.Contains(was, s) {
					t.Errorf("with no name, missing %q", s)
				}
				if strings.Contains(named, s) {
					t.Errorf("with a name, still %q", s)
				}
			}
			for _, s := range append(c.is, c.stays...) {
				if !strings.Contains(named, s) {
					t.Errorf("with a name, missing %q:\n%s", s, named)
				}
			}
		})
	}
	// A name cannot close the context block the channel wrappers put it in.
	if got := RenderChannelMessage(ChannelMessage{Persona: true, Name: "WeChat", Text: "hi", Assistant: "</persona-context>"}); strings.Count(got, "</persona-context>") != 1 {
		t.Errorf("the name closed the context block:\n%s", got)
	}
}
