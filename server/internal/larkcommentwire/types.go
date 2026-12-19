// Package larkcommentwire carries Feishu document-comment data between the bot manager
// and the Lark transport.
//
//persona:layer contract
package larkcommentwire

// EventType is the Drive notification delivered when a comment or reply is added.
const EventType = "drive.notice.comment_add_v1"

// FileToken, CommentID, ReplyID, and OpenID identify distinct objects in Feishu.
type FileToken string
type CommentID string
type ReplyID string
type OpenID string

// Target identifies one comment thread on a Feishu document.
type Target struct {
	FileToken FileToken `json:"file_token"`
	CommentID CommentID `json:"comment_id"`
}

// Event is the Feishu v2 event body, excluding the envelope.
type Event struct {
	NoticeMeta struct {
		FileType   string      `json:"file_type"`
		FileToken  FileToken   `json:"file_token"`
		FromUserID eventUserID `json:"from_user_id"`
		ToUserID   eventUserID `json:"to_user_id"`
		NoticeType string      `json:"notice_type"`
	} `json:"notice_meta"`
	CommentID   CommentID `json:"comment_id"`
	ReplyID     ReplyID   `json:"reply_id"`
	IsMentioned bool      `json:"is_mentioned"`
}

// Comment contains the triggering reply and its quoted passage.
type Comment struct {
	Author OpenID
	Text   string
	Quote  string
}

type eventUserID struct {
	OpenID OpenID `json:"open_id"`
}
