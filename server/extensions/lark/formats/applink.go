// Package formats parses Lark connector values and encodes approved messages.
// The active connector owns reads, visibility checks and writes.
//
//persona:layer library
package formats

import (
	"cmp"
	"net/url"
	"strings"
)

const (
	feishuHost = "applink.feishu.cn"
	larkHost   = "applink.larksuite.com"
	chatPath   = "/client/chat/open"
	threadPath = "/client/thread/open"
)

// ThreadAppLink builds a new link for a message in a known topic.
func ThreadAppLink(brand, chat, thread, message string) string {
	host := feishuHost
	if strings.EqualFold(brand, "lark") {
		host = larkHost
	}
	return "https://" + host + threadPath + "?" + url.Values{
		"open_chat_id": {chat}, "open_thread_id": {thread}, "message_id": {message},
	}.Encode()
}

func parseSourceLink(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil ||
		(u.Host != feishuHost && u.Host != larkHost) ||
		(u.Path != chatPath && u.Path != threadPath) {
		return nil
	}
	return u
}

// SourceAppLink keeps a recognized link byte-for-byte, including its original
// query spelling, message position, escaping and fragment.
func SourceAppLink(raw string) string {
	if parseSourceLink(raw) == nil {
		return ""
	}
	return raw
}

// ThreadMessageChatID returns no chat if the message and source disagree.
// Only open_chat_id supplies a chat ID. Older openChatId links are display-only.
func ThreadMessageChatID(id, raw string) string {
	id = strings.TrimSpace(id)
	linkChat := ""
	if link := parseSourceLink(raw); link != nil {
		linkChat = strings.TrimSpace(link.Query().Get("open_chat_id"))
	}
	if id != "" && linkChat != "" && id != linkChat {
		return ""
	}
	return cmp.Or(id, linkChat)
}
