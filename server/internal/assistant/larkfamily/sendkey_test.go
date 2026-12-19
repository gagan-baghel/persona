package larkfamily

import "testing"

func TestIsSendKeyBackstop(t *testing.T) {
	send := []string{
		"lark:POST /conversations/*/messages",
		"lark:POST /conversations/oc_1/messages",
		"lark:POST /open-apis/im/v1/messages",
		"lark:POST /im/messages/b1/reply",
		"lark:POST /open-apis/mail/v1/user_mailboxes/me/messages/send",
		"lark:POST /drive/v1/files/f1/comments",
		"lark:CLI /im/+messages-send",
		"lark:CLI /im/+messages-reply",
		"lark:CLI /im/messages/send",
		"lark:CLI /mail/user_mailboxes/messages/send",
		"lark:CLI /drive/files/comments/create",
		// Real lark-cli 1.0.100 comment/reply/share surfaces the node net closes too.
		"lark:CLI /drive/+add-comment",
		"lark:CLI /drive/+add-reply",
		"lark:CLI /drive/+update-reply",
		"lark:CLI /drive/+react-reply",
		"lark:CLI /drive/+resolve-comment",
		"lark:CLI /drive/file.comments/create_v2",
		"lark:CLI /drive/file.comments/patch",
		"lark:CLI /drive/file.comment.replys/create",
		"lark:CLI /okr/+comment-create",
		"lark:CLI /okr/+comment-solve",
		"lark:CLI /task/+comment",
		"lark:CLI /task/comments/create",
		"lark:CLI /mail/+share-to-chat",
		"lark:CLI /im/messages/urgent_app",
		"lark:CLI /im/messages/urgent_phone",
		"lark:CLI /im/reactions/create",
		"lark:CLI /apps/+chat",
		"lark:CLI /im/messages/create",
		"lark:CLI /im/+messages-edit",
		// Typed message edit verbs the node taxonomy already treats as outbound.
		"lark:CLI /im/messages/patch",
		"lark:CLI /im/messages/update",
		// Domain-agnostic OpenAPI comment routes outside the IM/drive/docs whitelist.
		"lark:POST /open-apis/task/v2/comments",
		"lark:POST /open-apis/okr/v1/comments",
		"lark:POST /open-apis/task/v2/tasks/t1/comments",
		"lark:POST /open-apis/base/v1/apps/a/comments",
		// A literal query/fragment suffix must not hide the emit or erase its noun.
		"lark:CLI /drive/+add-comment?x=1",
		"lark:CLI /im/messages/create?x=1",
		"lark:CLI /im/messages/patch#section",
	}
	for _, k := range send {
		if !IsSendKey(k) {
			t.Errorf("expected send key %q to be blocked", k)
		}
	}
	nonSend := []string{
		"lark:GET /conversations/*/messages", // a read, not a write/send
		"lark:POST /base/*/tables/*/records",
		"lark:GET /open-apis/im/v1/chats",
		"lark:DELETE /messages/m1", // deletion is its own boundary, not a message send
		"tool:Bash",
		"lark-cli:im", // family key, not a session route key
		// Comment/reply reads and mail read-shaped actions must stay rememberable.
		"lark:CLI /drive/+list-comments",
		"lark:CLI /drive/+batch-query-comments",
		"lark:CLI /drive/file.comments/list",
		"lark:CLI /drive/file.comment.replys/list",
		"lark:CLI /okr/+comment-list",
		"lark:CLI /okr/+comment-get",
		"lark:CLI /task/comments/list",
		"lark:CLI /im/reactions/list",
		"lark:CLI /mail/user_mailboxes/messages/send_status",
		"lark:CLI /mail/user_mailboxes/settings/send_as",
		// Draft create/edit do not emit; deletes are the deletion boundary.
		"lark:CLI /mail/+draft-create",
		"lark:CLI /mail/+draft-edit",
		"lark:CLI /mail/user_mailbox.drafts/create",
		"lark:CLI /im/chats/create", // creating a group chat is not sending a message
		"lark:CLI /im/+chat-update", // chat metadata edit, not a message emit
		"lark:CLI /drive/+delete-reply",
		"lark:CLI /okr/+comment-delete",
		// A query suffix on a read must still resolve to the read verb, not to an emit.
		"lark:CLI /drive/+list-comments?page=1",
		"lark:GET /open-apis/task/v2/comments", // reads stay outside the write-only comment rule
	}
	for _, k := range nonSend {
		if IsSendKey(k) {
			t.Errorf("non-send key %q must not be blocked", k)
		}
	}
}

func TestWithoutSendKeys(t *testing.T) {
	in := []string{"lark:POST /base/*/tables/*/records", "lark:POST /conversations/*/messages"}
	got := WithoutSendKeys(in)
	if len(got) != 1 || got[0] != in[0] {
		t.Fatalf("filtered = %v, want only the base key", got)
	}
	if len(in) != 2 {
		t.Fatal("input slice must not be mutated")
	}
	if !CardHasSendKey(in) {
		t.Fatal("mixed card must report a send key")
	}
	if CardHasSendKey([]string{"lark:POST /base/x"}) {
		t.Fatal("non-send card must not report a send key")
	}
}
