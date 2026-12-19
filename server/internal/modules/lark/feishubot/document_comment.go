package feishubot

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/larkcommentwire"
)

type documentCommentElement struct {
	Type    string `json:"type"`
	TextRun struct {
		Text string `json:"text"`
	} `json:"text_run"`
}

type documentCommentReply struct {
	ID      larkcommentwire.ReplyID `json:"reply_id"`
	UserID  larkcommentwire.OpenID  `json:"user_id"`
	Content struct {
		Elements []documentCommentElement `json:"elements"`
	} `json:"content"`
}

func documentCommentPath(target larkcommentwire.Target) string {
	return "/open-apis/drive/v1/files/" + url.PathEscape(string(target.FileToken)) + "/comments"
}

func commentReplyText(reply documentCommentReply) string {
	var text strings.Builder
	for _, part := range reply.Content.Elements {
		if part.Type == "text_run" {
			text.WriteString(part.TextRun.Text)
		}
	}
	return strings.TrimSpace(html.UnescapeString(text.String()))
}

// ReadDocumentComment reads only the triggering comment, then pages replies when the notification
// points past the batch response's embedded replies. The event provides identity, not comment text.
func (c *Client) ReadDocumentComment(ctx context.Context, target larkcommentwire.Target, replyID larkcommentwire.ReplyID) (larkcommentwire.Comment, error) {
	const query = "?file_type=docx&user_id_type=open_id"
	base := documentCommentPath(target)
	var batch struct {
		Items []struct {
			ID        larkcommentwire.CommentID `json:"comment_id"`
			Quote     string                    `json:"quote"`
			ReplyList struct {
				Replies []documentCommentReply `json:"replies"`
			} `json:"reply_list"`
		} `json:"items"`
	}
	body := map[string][]string{"comment_ids": {string(target.CommentID)}}
	if err := c.callRetry(ctx, "read document comment", http.MethodPost, base+"/batch_query"+query, body, &batch, true); err != nil {
		return larkcommentwire.Comment{}, err
	}
	for _, item := range batch.Items {
		if item.ID != target.CommentID {
			continue
		}
		for i, reply := range item.ReplyList.Replies {
			if reply.ID == replyID || replyID == "" && i == 0 {
				return larkcommentwire.Comment{Author: reply.UserID, Text: commentReplyText(reply), Quote: item.Quote}, nil
			}
		}
		path := base + "/" + url.PathEscape(string(target.CommentID)) + "/replies" + query + "&page_size=50"
		var pageToken string
		for range 3 {
			var page struct {
				Items     []documentCommentReply `json:"items"`
				HasMore   bool                   `json:"has_more"`
				PageToken string                 `json:"page_token"`
			}
			pagePath := path
			if pageToken != "" {
				pagePath += "&page_token=" + url.QueryEscape(pageToken)
			}
			if err := c.call(ctx, "read document comment replies", http.MethodGet, pagePath, nil, &page); err != nil {
				return larkcommentwire.Comment{}, err
			}
			for i, reply := range page.Items {
				if reply.ID == replyID || replyID == "" && pageToken == "" && i == 0 {
					return larkcommentwire.Comment{Author: reply.UserID, Text: commentReplyText(reply), Quote: item.Quote}, nil
				}
			}
			if !page.HasMore || page.PageToken == "" || page.PageToken == pageToken {
				break
			}
			pageToken = page.PageToken
		}
		break
	}
	return larkcommentwire.Comment{}, errors.New("feishu: the triggering document comment is unavailable")
}

// ReplyDocumentComment writes a plain-text reply to the original thread. Drive does not supply
// a write idempotency key, so an ambiguous transport failure is never retried as another post.
func (c *Client) ReplyDocumentComment(ctx context.Context, target larkcommentwire.Target, text string) (string, error) {
	var body documentCommentReply
	element := documentCommentElement{Type: "text_run"}
	element.TextRun.Text = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(text)
	body.Content.Elements = []documentCommentElement{element}
	var out struct {
		ReplyID string `json:"reply_id"`
	}
	path := documentCommentPath(target) + "/" + url.PathEscape(string(target.CommentID)) + "/replies?file_type=docx"
	if err := c.call(ctx, "reply to document comment", http.MethodPost, path, body, &out); err != nil {
		return "", err
	}
	return out.ReplyID, nil
}
