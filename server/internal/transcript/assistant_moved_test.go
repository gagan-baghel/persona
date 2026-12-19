package transcript_test

// Tests that lived in the assistant root package although they test only this package's API (#7891).

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const timeoutAsk = "Which test framework should the new package use?"

// The Agent's transcript keeps the timeout's answer as the AskUserQuestion result. In every language the timeline
// reads it as an unanswered question (transcript.OwnerAnsweredDecisionTool).
func TestQuestionTimedOutAnswerIsNotTheOwnersDecision(t *testing.T) {
	for _, language := range []string{"", "English", "日本語"} {
		text := strings.TrimSpace(prompts.RenderQuestionTimedOut(prompts.QuestionTimedOut{Language: language, Minutes: 30}))
		result := proto.Item{Kind: proto.KindToolResult, Text: fmt.Sprintf("User has answered your questions: %q=%q", timeoutAsk, text)}
		if transcript.OwnerAnsweredDecisionTool(proto.Item{ToolName: "AskUserQuestion"}, result) != "" {
			t.Fatalf("language %q: the timeline takes the timeout's answer for the owner's: %s", language, text)
		}
	}
}
