package larkgate

import "testing"

// TestIsOutboundEmitRealLarkCLICommands locks the hard boundary against the real lark-cli 1.0.100 surface. The
// earlier net only recognised slash-shaped `comments/create` routes and missed the shortcut and dotted-resource
// spellings the CLI actually ships (`drive +add-comment`, `file.comments/create_v2`, `okr +comment-create`,
// `task +comment`, `mail +share-to-chat`, `im messages urgent_app`, `apps +chat`), which then gained family keys
// and Full-access bypass.
func TestIsOutboundEmitRealLarkCLICommands(t *testing.T) {
	g := Classifier{}
	emit := []string{
		// IM send/reply/forward and identity-specific urgent suffixes.
		"/im/+messages-send",
		"/im/+messages-reply",
		"/im/messages/send",
		"/im/messages/urgent",
		"/im/messages/urgent_app",
		"/im/messages/urgent_phone",
		"/im/messages/urgent_sms",
		"/im/messages/om_1/reply",
		"/im/threads/forward",
		"/im/reactions/create",
		"/im/+messages-edit",  // editing a sent message, same boundary as typed messages/patch
		"/im/messages/patch",  // real 1.0.100 card-update route (user and bot identities)
		"/im/messages/update", // same typed edit shape under the rename verb
		// Query/fragment suffixes cannot erase the terminal emit noun or anchor.
		"/drive/+add-comment?x=1",
		"/im/messages/create?x=1",
		"/im/messages/patch#section",
		// Comments and replies across every domain, shortcut and dotted-resource spellings.
		"/drive/+add-comment",
		"/drive/+add-reply",
		"/drive/+update-reply",
		"/drive/+react-reply",
		"/drive/+resolve-comment",
		"/drive/+restore-comment",
		"/drive/file.comments/create_v2",
		"/drive/file.comments/patch",
		"/drive/file.comment.replys/create",
		"/okr/+comment-create",
		"/okr/+comment-patch",
		"/okr/+comment-solve",
		"/okr/+comment-reopen",
		"/task/+comment",
		"/task/comments/create",
		"/task/comments/patch",
		// A batch write is still an emit; "batch" alone is not a read verb (query/get are).
		"/drive/+batch-create-comments",
		// Mail emit and sharing a mail into a chat.
		"/mail/+send",
		"/mail/+reply",
		"/mail/+reply-all",
		"/mail/+forward",
		"/mail/+draft-send",
		"/mail/+send-receipt",
		"/mail/+share-to-chat",
		"/mail/user_mailbox.drafts/send",
		// A non-IM domain that still sends into a session.
		"/apps/+chat",
	}
	for _, p := range emit {
		if !g.IsOutboundEmit("CLI", p) {
			t.Errorf("IsOutboundEmit(CLI %q) = false, want true", p)
		}
	}
}

// TestIsNotOutboundEmitReadsAndDeletes keeps the owner's "everything but sending" policy: comment/reaction reads,
// calendar responses, drafts that are not sent, share *settings* and deletion stay outside the emit boundary.
func TestIsNotOutboundEmitReadsAndDeletes(t *testing.T) {
	g := Classifier{}
	quiet := []string{
		"/drive/+list-comments",
		"/drive/+list-comments?page=1",
		"/drive/+batch-query-comments",
		"/drive/file.comments/list",
		"/drive/file.comment.replys/list",
		"/okr/+comment-list",
		"/okr/+comment-get",
		"/okr/+comment-detail",
		"/task/comments/list",
		"/task/comments/get",
		"/im/reactions/list",
		"/calendar/+rsvp",
		"/calendar/+join-event",
		"/mail/+draft-create",
		"/mail/+draft-edit",
		"/mail/+decline-receipt",
		"/mail/user_mailbox.messages/send_status",
		"/mail/user_mailbox.settings/send_as",
		"/base/+dashboard-share-get",
		"/base/+dashboard-share-update",
		"/base/+form-share-get",
		"/base/+record-share-link-create",
		// Deletes are the separate deletion boundary, not a message emit.
		"/drive/+delete-reply",
		"/drive/file.comment.replys/delete",
		"/okr/+comment-delete",
		"/task/comments/delete",
		"/im/reactions/delete",
	}
	for _, p := range quiet {
		if g.IsOutboundEmit("CLI", p) {
			t.Errorf("IsOutboundEmit(CLI %q) = true, want false (read/draft/settings/delete)", p)
		}
	}
}

// TestFlagValueKeepsBotWhenTrailingKnownBoolLooksUnknown locks the pflag last-value fix: `--as bot --json` must
// still resolve to bot even though --json is not in the module's tiny bool allowlist, while an ambiguous flag
// before --as still fails closed.
func TestFlagValueBotInterspersed(t *testing.T) {
	if got := flagValue([]string{"+messages-send", "--as", "bot", "--json"}, "--as"); got != "bot" {
		t.Fatalf("--as bot --json = %q, want bot", got)
	}
	if got := flagValue([]string{"--as=bot", "--json"}, "--as"); got != "bot" {
		t.Fatalf("--as=bot --json = %q, want bot", got)
	}
	// An unknown flag followed by the --as token may consume it; do not invent bot.
	if got := flagValue([]string{"--weird", "--as", "bot"}, "--as"); got != "" {
		t.Fatalf("ambiguous leading flag gave actor %q, want empty (fail closed)", got)
	}
}
