package node

import "testing"

func TestLarkCallFamilyKey(t *testing.T) {
	cases := []struct {
		name string
		c    larkCall
		want string
	}{
		{"base write", larkCall{CLI: true, Method: "CLI", Path: "/base/+record-batch-create", Args: []string{"base", "+record-batch-create"}}, "lark-cli:base"},
		{"base read variant", larkCall{CLI: true, Method: "CLI", Path: "/base/+record-list"}, "lark-cli:base"},
		{"docs fetch", larkCall{CLI: true, Method: "CLI", Path: "/docs/+fetch"}, "lark-cli:docs"},
		{"docx get", larkCall{CLI: true, Method: "CLI", Path: "/docx/+get"}, "lark-cli:docx"},
		{"calendar rsvp", larkCall{CLI: true, Method: "CLI", Path: "/calendar/+rsvp"}, "lark-cli:calendar"},
		{"drive delete is still drive family", larkCall{CLI: true, Method: "CLI", Path: "/drive/files/delete"}, "lark-cli:drive"},
		{"drive delete semantic suffix", larkCall{CLI: true, Method: "CLI", Path: "/drive/files/batch_delete"}, "lark-cli:drive"},
		{"raw api im read", larkCall{CLI: true, Method: "GET", Path: "/open-apis/im/v1/chats"}, "lark-cli:im"},
		{"raw api base", larkCall{CLI: true, Method: "GET", Path: "/open-apis/base/v1/apps"}, "lark-cli:base"},
		// Every outward message action is excluded from family keys, not only IM shortcuts.
		{"im send shortcut", larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-send", Args: []string{"im", "+messages-send", "--as", "user"}}, ""},
		{"im reply shortcut", larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-reply"}, ""},
		{"im generated create", larkCall{CLI: true, Method: "CLI", Path: "/im/messages/create"}, ""},
		{"im messages patch edit", larkCall{CLI: true, Method: "CLI", Path: "/im/messages/patch"}, ""},
		{"im messages update edit", larkCall{CLI: true, Method: "CLI", Path: "/im/messages/update"}, ""},
		{"im create with query suffix", larkCall{CLI: true, Method: "CLI", Path: "/im/messages/create?x=1"}, ""},
		{"drive comment with query suffix", larkCall{CLI: true, Method: "CLI", Path: "/drive/+add-comment?x=1"}, ""},
		{"drive comment read with query", larkCall{CLI: true, Method: "CLI", Path: "/drive/+list-comments?page=1"}, "lark-cli:drive"},
		{"im invented send suffix", larkCall{CLI: true, Method: "CLI", Path: "/im/+invented-send"}, ""},
		{"mail send", larkCall{CLI: true, Method: "CLI", Path: "/mail/user_mailboxes/messages/send"}, ""},
		{"mail shortcut send", larkCall{CLI: true, Method: "CLI", Path: "/mail/+send"}, ""},
		{"doc comment create", larkCall{CLI: true, Method: "CLI", Path: "/drive/files/comments/create"}, ""},
		// Real lark-cli 1.0.100 spellings the broad net must catch (review #28424).
		{"drive add-comment shortcut", larkCall{CLI: true, Method: "CLI", Path: "/drive/+add-comment"}, ""},
		{"drive add-reply shortcut", larkCall{CLI: true, Method: "CLI", Path: "/drive/+add-reply"}, ""},
		{"drive react-reply shortcut", larkCall{CLI: true, Method: "CLI", Path: "/drive/+react-reply"}, ""},
		{"drive resolve-comment shortcut", larkCall{CLI: true, Method: "CLI", Path: "/drive/+resolve-comment"}, ""},
		{"drive dotted comments create_v2", larkCall{CLI: true, Method: "CLI", Path: "/drive/file.comments/create_v2"}, ""},
		{"drive dotted replys create", larkCall{CLI: true, Method: "CLI", Path: "/drive/file.comment.replys/create"}, ""},
		{"okr comment-create", larkCall{CLI: true, Method: "CLI", Path: "/okr/+comment-create"}, ""},
		{"task comment shortcut", larkCall{CLI: true, Method: "CLI", Path: "/task/+comment"}, ""},
		{"mail share-to-chat", larkCall{CLI: true, Method: "CLI", Path: "/mail/+share-to-chat"}, ""},
		{"im urgent_app suffix", larkCall{CLI: true, Method: "CLI", Path: "/im/messages/urgent_app"}, ""},
		{"im messages-edit shortcut", larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-edit"}, ""},
		{"apps session chat", larkCall{CLI: true, Method: "CLI", Path: "/apps/+chat"}, ""},
		// Comment/reply reads and drafts stay family-grantable.
		{"drive list-comments read", larkCall{CLI: true, Method: "CLI", Path: "/drive/+list-comments"}, "lark-cli:drive"},
		{"okr comment-list read", larkCall{CLI: true, Method: "CLI", Path: "/okr/+comment-list"}, "lark-cli:okr"},
		{"task comments list read", larkCall{CLI: true, Method: "CLI", Path: "/task/comments/list"}, "lark-cli:task"},
		{"mail draft-create not sent", larkCall{CLI: true, Method: "CLI", Path: "/mail/+draft-create"}, "lark-cli:mail"},
		{"calendar rsvp stays family", larkCall{CLI: true, Method: "CLI", Path: "/calendar/+rsvp"}, "lark-cli:calendar"},
		{"raw api send", larkCall{CLI: true, Method: "POST", Path: "/open-apis/im/v1/messages"}, ""},
		{"raw api mail send", larkCall{CLI: true, Method: "POST", Path: "/open-apis/mail/v1/user_mailboxes/x/messages/send"}, ""},
		{"raw api comment", larkCall{CLI: true, Method: "POST", Path: "/open-apis/drive/v1/files/x/comments"}, ""},
		// Non-CLI gate calls and unknown routes are outside the scheme.
		{"http gate call", larkCall{CLI: false, Method: "POST", Path: "/messages"}, ""},
		{"unknown cli route", larkCall{CLI: true, Method: "CLI", Path: "/"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := larkCallFamilyKey(tc.c); got != tc.want {
				t.Fatalf("larkCallFamilyKey() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLarkFamilyKeysDedupAndSendExclusion(t *testing.T) {
	base := larkCall{CLI: true, Method: "CLI", Path: "/base/+record-batch-create"}
	baseRead := larkCall{CLI: true, Method: "CLI", Path: "/base/+record-list"}
	docs := larkCall{CLI: true, Method: "CLI", Path: "/docs/+fetch"}
	send := larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-send"}

	// Static non-send calls generalize to families and deduplicate.
	got := larkFamilyKeys([]larkCall{base, baseRead, docs}, true)
	want := []string{"lark-cli:base", "lark-cli:docs"}
	if len(got) != len(want) {
		t.Fatalf("keys = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("keys = %v, want %v", got, want)
		}
	}

	// A send anywhere makes the whole card un-family-grantable: no partial family key may cover a compound.
	if got := larkFamilyKeys([]larkCall{base, send}, true); got != nil {
		t.Fatalf("mixed send must yield nil family keys, got %v", got)
	}
	if got := larkFamilyKeys([]larkCall{send}, true); got != nil {
		t.Fatalf("send-only must yield nil family keys, got %v", got)
	}

	// Dynamic/unbound commands fail closed even without a parsed send.
	if got := larkFamilyKeys([]larkCall{base}, false); got != nil {
		t.Fatalf("non-static command must yield nil keys, got %v", got)
	}
}

func TestLarkUserMessageSendActor(t *testing.T) {
	userSend := larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-send", Args: []string{"im", "+messages-send", "--text", "hi"}}
	if !larkCallUserMessageSend(userSend) {
		t.Fatal("default actor send must be a user message send")
	}
	botSend := larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-send", Args: []string{"im", "+messages-send", "--as", "bot"}}
	if larkCallUserMessageSend(botSend) {
		t.Fatal("explicit --as bot send keeps the documented bot exemption")
	}
	replyUser := larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-reply", Args: []string{"im", "+messages-reply", "--as=user"}}
	if !larkCallUserMessageSend(replyUser) {
		t.Fatal("--as=user reply must be a user message send")
	}
	lastWins := larkCall{CLI: true, Method: "CLI", Path: "/im/+messages-send", Args: []string{"im", "+messages-send", "--as", "bot", "--as", "user"}}
	if !larkCallUserMessageSend(lastWins) {
		t.Fatal("last --as value wins: --as bot --as user is an owner send")
	}
	// Raw API, mail and comment calls cannot claim the bot shortcut exemption even with --as bot.
	for _, c := range []larkCall{
		{CLI: true, Method: "POST", Path: "/open-apis/im/v1/messages", Args: []string{"api", "POST", "/open-apis/im/v1/messages", "--as", "bot"}},
		{CLI: true, Method: "POST", Path: "/open-apis/mail/v1/user_mailboxes/x/messages/send", Args: []string{"--as", "bot"}},
		{CLI: true, Method: "CLI", Path: "/mail/user_mailboxes/messages/send", Args: []string{"mail", "messages", "send", "--as", "bot"}},
		{CLI: true, Method: "CLI", Path: "/drive/files/comments/create", Args: []string{"drive", "files", "comments", "create", "--as", "bot"}},
	} {
		if !larkCallUserMessageSend(c) {
			t.Fatalf("outbound call %s %s must stay an owner boundary despite --as bot", c.Method, c.Path)
		}
	}
	// Generic extension-gate conversation messages are outbound too, independent of the lark module.
	gateSend := larkCall{CLI: false, Method: "POST", Path: "/conversations/c1/messages"}
	if !larkCallUserMessageSend(gateSend) {
		t.Fatal("generic gate conversation send must be an owner outbound boundary")
	}
	baseWrite := larkCall{CLI: true, Method: "CLI", Path: "/base/+record-batch-create"}
	if larkCallUserMessageSend(baseWrite) {
		t.Fatal("a base write is not a message send")
	}
	deleteCall := larkCall{CLI: true, Method: "CLI", Path: "/drive/files/delete"}
	if larkCallUserMessageSend(deleteCall) {
		t.Fatal("a deletion is not an outbound message send (it stays a non-send write)")
	}
}

func TestLarkFamilyKeysMixedOutboundPoison(t *testing.T) {
	base := larkCall{CLI: true, Method: "CLI", Path: "/base/+record-batch-create"}
	docs := larkCall{CLI: true, Method: "CLI", Path: "/docs/+fetch"}
	// A mail/comment/generic outbound anywhere poisons the whole compound card.
	for _, outbound := range []larkCall{
		{CLI: true, Method: "CLI", Path: "/mail/user_mailboxes/messages/send"},
		{CLI: true, Method: "CLI", Path: "/drive/files/comments/create"},
		{CLI: false, Method: "POST", Path: "/conversations/c1/messages"},
	} {
		if got := larkFamilyKeys([]larkCall{base, docs, outbound}, true); got != nil {
			t.Fatalf("compound with outbound %s %s must name no family, got %v", outbound.Method, outbound.Path, got)
		}
	}
}
