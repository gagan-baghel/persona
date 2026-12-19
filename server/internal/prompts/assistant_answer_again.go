package prompts

import "strings"

// AssistantAnswerAgainDangling is one tool call whose result was never durably
// recorded because the process was killed while it ran.
type AssistantAnswerAgainDangling struct {
	Name    string
	Summary string
}

// AssistantAnswerAgain asks for a single written reply to the owner's last input.
// Interrupted selects the restart-resume wording instead of the ordinary empty-turn
// re-ask. Dangling names unknown-result calls so the model can verify them with
// read-only tools and must not assume a side effect succeeded. The automatic
// continuation is an ordinary fully-tooled turn; calls with a recorded result stay in
// the resumed transcript and are not re-executed, while a dangling call whose effect
// cannot be confirmed is reported as unknown rather than blindly repeated.
type AssistantAnswerAgain struct {
	Language    string
	Interrupted bool
	Dangling    []AssistantAnswerAgainDangling
}

func RenderAssistantAnswerAgain(m AssistantAnswerAgain) string {
	// The dangling list is rendered outside the template to keep the three-language
	// branches simple; the section itself carries the same language as the prompt.
	section := renderDanglingSection(m.Language, m.Dangling)
	return render("assistant/answer_again", struct {
		Language        string
		Interrupted     bool
		DanglingSection string
	}{m.Language, m.Interrupted, section})
}

func renderDanglingSection(language string, calls []AssistantAnswerAgainDangling) string {
	if len(calls) == 0 {
		return ""
	}
	var head, action string
	switch language {
	case "简体中文", "zh-Hans", "zh":
		head = "以下工具调用在被杀时正在执行，结果没有落盘，是否已经生效未知：\n"
		action = "本次续跑可以正常使用只读工具核实状态；不要盲目重做这些调用，尤其不要在无法确认是否已生效时重复发起写操作（发消息、评论、合并、写库等）。若核实后仍无法确认其结果，不要断言成功或声称已完成，应明确说明该操作结果未知、需要人工确认。"
	case "日本語", "ja":
		head = "次のツール呼び出しは実行中に停止され、結果が保存されていないため、効果の有無が不明です。\n"
		action = "この再開では読み取り専用ツールで通常どおり確認できます。効果が不明な呼び出しを盲目的に再実行せず、特に確認できない書き込み（メッセージ送信・コメント・マージ・DB 書き込みなど）を重複させないでください。確認しても結果が分からない場合は、成功や完了と断言せず、結果不明で人手の確認が必要だと明記してください。"
	default:
		head = "The following tool calls were running when the process was killed and their result was never recorded, so whether they took effect is unknown:\n"
		action = "This continuation may use read-only tools normally to verify state. Do not blindly repeat these calls, and never duplicate a write (sending a message, commenting, merging, writing a database) when you cannot confirm whether it already took effect. If you still cannot confirm the outcome, do not claim success or completion; state that the result is unknown and needs a human check."
	}
	var b strings.Builder
	b.WriteString(head)
	for _, c := range calls {
		b.WriteString("- ")
		b.WriteString(c.Name)
		if c.Summary != "" {
			switch language {
			case "简体中文", "zh-Hans", "zh":
				b.WriteString("（参数摘要：")
			case "日本語", "ja":
				b.WriteString("（引数: ")
			default:
				b.WriteString(" (arguments: ")
			}
			b.WriteString(c.Summary)
			b.WriteString("）")
		}
		b.WriteByte('\n')
	}
	b.WriteString(action)
	return strings.TrimRight(b.String(), "\n")
}
