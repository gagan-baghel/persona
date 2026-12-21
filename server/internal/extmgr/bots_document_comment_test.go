package extmgr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/larkcommentwire"
)

func TestDocumentCommentOwnerMentionRepliesInPlace(t *testing.T) {
	w := newBotWorld(t)
	w.pair(t)
	w.api.mu.Lock()
	w.api.extra = func(out http.ResponseWriter, r *http.Request, body []byte) bool {
		switch r.Method + " " + r.URL.Path {
		case "POST /open-apis/drive/v1/files/doc_example/comments/batch_query":
			if r.URL.Query().Get("user_id_type") != "open_id" || r.URL.Query().Get("file_type") != "docx" ||
				string(body) != `{"comment_ids":["comment_example"]}` {
				t.Error("wrong query for the triggering comment")
			}
			_, _ = io.WriteString(out, `{"code":0,"data":{"items":[{"comment_id":"comment_example","quote":"Early results","reply_list":{"replies":[{"reply_id":"initial","user_id":"ou_me","content":{"elements":[{"type":"text_run","text_run":{"text":"An older comment"}}]}}]}}]}}`)
		case "GET /open-apis/drive/v1/files/doc_example/comments/comment_example/replies":
			_, _ = io.WriteString(out, `{"code":0,"data":{"items":[{"reply_id":"reply_example","user_id":"ou_me","content":{"elements":[{"type":"person","person":{"user_id":"ou_bot"}},{"type":"text_run","text_run":{"text":"Summarize these results."}}]}}]}}`)
		case "GET /open-apis/docx/v1/documents/doc_example":
			_, _ = io.WriteString(out, `{"code":0,"data":{"document":{"title":"Example"}}}`)
		case "GET /open-apis/docx/v1/documents/doc_example/raw_content":
			_, _ = io.WriteString(out, `{"code":0,"data":{"content":"One out of two attempts succeeded."}}`)
		case "POST /open-apis/drive/v1/files/doc_example/comments/comment_example/replies":
			if r.URL.Query().Get("file_type") != "docx" {
				t.Error("reply must target a docx thread")
			}
			var posted struct {
				Content struct {
					Elements []struct {
						Type    string `json:"type"`
						TextRun struct {
							Text string `json:"text"`
						} `json:"text_run"`
					} `json:"elements"`
				} `json:"content"`
			}
			if err := json.Unmarshal(body, &posted); err != nil || len(posted.Content.Elements) != 1 ||
				posted.Content.Elements[0].Type != "text_run" || posted.Content.Elements[0].TextRun.Text != "One succeeded." {
				t.Error("reply must be one plain-text comment")
			}
			_, _ = io.WriteString(out, `{"code":0,"data":{"reply_id":"bot_reply"}}`)
		default:
			return false
		}
		return true
	}
	w.api.mu.Unlock()

	now := time.Now()
	official := botcard.WithOfficialConnection(w.ctx)
	deliver := func(ctx context.Context, id, from, to string, mentioned bool, at time.Time) {
		t.Helper()
		event := map[string]any{
			"comment_id": "comment_example", "reply_id": "reply_example", "is_mentioned": mentioned,
			"notice_meta": map[string]any{
				"file_type": "docx", "file_token": "doc_example", "notice_type": "add_reply",
				"from_user_id": map[string]string{"open_id": from}, "to_user_id": map[string]string{"open_id": to},
			},
		}
		payload, err := json.Marshal(map[string]any{
			"schema": "2.0", "header": map[string]string{
				"app_id": "cli_test", "event_id": id, "event_type": larkcommentwire.EventType,
				"create_time": strconv.FormatInt(at.UnixMilli(), 10),
			}, "event": event,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.h.botEvent(ctx, payload); err != nil {
			t.Fatal(err)
		}
	}
	deliver(w.ctx, "unverified", "ou_me", "ou_bot", true, now)
	deliver(official, "other-user", "ou_other", "ou_bot", true, now)
	deliver(official, "not-mentioned", "ou_me", "ou_bot", false, now)
	deliver(official, "different-recipient", "ou_me", "ou_other", true, now)
	deliver(official, "old-event", "ou_me", "ou_bot", true, now.Add(-time.Hour))
	deliver(official, "owner-event", "ou_me", "ou_bot", true, now)
	deliver(official, "owner-event", "ou_me", "ou_bot", true, now)

	eventually(t, 5*time.Second, "the document comment reached the assistant", func() bool {
		return len(w.a.got(assistantwire.MethodFeishuGuest)) == 1
	})
	var turn assistantwire.FeishuGuestTurn
	if err := json.Unmarshal(w.a.got(assistantwire.MethodFeishuGuest)[0], &turn); err != nil {
		t.Fatal(err)
	}
	if len(turn.Tools) != 0 || strings.Contains(string(turn.ChatID), "doc_example") ||
		!strings.Contains(turn.Question, "Summarize these results.") ||
		!strings.Contains(turn.Question, "Early results") || !strings.Contains(turn.Question, "One out of two attempts succeeded.") ||
		strings.Contains(turn.Question, "An older comment") {
		t.Fatalf("wrong isolated turn: %+v", turn)
	}
	if got := w.feishu(t, assistantwire.FeishuText, map[string]any{"guest": turn.ID, "text": "One succeeded."}); got["message_id"] != "bot_reply" {
		t.Fatalf("wrong reply result: %v", got)
	}
	if err := w.sendErr(assistantwire.FeishuText, map[string]any{"guest": turn.ID, "text": "Duplicate"}); err == nil {
		t.Fatal("posted the same document reply twice")
	}
	api, _ := w.h.botAPI()
	target := larkcommentwire.Target{FileToken: "doc_example", CommentID: "comment_example"}
	if _, ok := w.h.reserveDocumentComment(api, "cli_test", target, "reply_example", "ou_me"); ok {
		t.Fatal("a duplicate reply with a different event ID could reserve a new turn")
	}
}
