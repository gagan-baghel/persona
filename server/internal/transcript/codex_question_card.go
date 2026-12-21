package transcript

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// QuestionCard is the question card of an open call. Its id changes with the questions still open (a reply may answer
// one of several), so an answered one never carries over.
func (ask CodexAsk) QuestionCard(session, agent, cwd, title string, expiresAt time.Time) proto.Interaction {
	key := session + "\x00" + ask.CallID
	tool := "request_user_input"
	if ask.Async {
		tool = "request_user_input_async"
	}
	ix := proto.Interaction{
		SessionID: session, SessionTitle: title, Cwd: cwd, Kind: proto.IxQuestion, CreatedAt: ask.At.UTC(),
		ExpiresAt: expiresAt.UTC(), ToolName: tool, ToolUseID: ask.CallID, Agent: agent,
	}
	for _, q := range ask.Questions {
		if ask.Async && agent == "codex" {
			ix.NativeQuestionIndices = append(ix.NativeQuestionIndices, q.Index)
		}
		key += fmt.Sprintf("\x00%d", q.Index)
		options := q.Options
		if options == nil {
			options = []proto.QuestionOption{}
		}
		ix.Questions = append(ix.Questions, proto.Question{Question: q.Question, Header: q.Header, Options: options})
	}
	if ix.CreatedAt.IsZero() {
		// A rollout line without a timestamp still needs one stable, nonzero
		// occurrence on the wire. Wall-clock now would replace the same open
		// question on every scan and reject an answer to the displayed card.
		ix.CreatedAt = time.Unix(0, 0).UTC()
	}
	digest := sha256.Sum256([]byte(key))
	ix.ID = "cxq_" + hex.EncodeToString(digest[:8])
	return ix
}
