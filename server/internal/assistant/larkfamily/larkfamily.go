// Package larkfamily tells one Lark chat or message across the connector ids and id spaces Persona keeps Lark under
// (#28305): larkcli (sends through lark-cli, open-platform ids: oc_ chats, om_ messages), lark (the gateway's archive
// and the node's gate rows, the gateway's own ids) and larksync (the open-platform sync's archive). The sent-as-user
// marks of the knowledge base (kbsent) and the owner-style samples (ownerstyle) both match a ledger row to an archive
// line with it, and the hub's ledger names the chat of an Inbox reply with it.
//
//persona:layer library
package larkfamily

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/outboundvoice"
)

// The connector ids Lark goes under.
const (
	ConnectorGateway = "lark"
	ConnectorCLI     = "larkcli"
	ConnectorSync    = "larksync"
)

// IsSource says whether s (a connector id or an archive source, space around it aside) is one of Lark's.
func IsSource(s string) bool {
	switch strings.TrimSpace(s) {
	case ConnectorGateway, ConnectorCLI, ConnectorSync:
		return true
	default:
		return false
	}
}

// Connectors are Lark's connector ids, sorted: the ledger is read under each for one Lark chat.
func Connectors() []string { return []string{ConnectorGateway, ConnectorCLI, ConnectorSync} }

// IsOpenPlatformID says whether id is an open-platform chat or user id (oc_, ou_, on_), not a gateway one.
func IsOpenPlatformID(id string) bool {
	return strings.HasPrefix(id, "oc_") || strings.HasPrefix(id, "ou_") || strings.HasPrefix(id, "on_")
}

// SameRefSpace says whether two Lark message ids are of one id space: both open-platform (om_) or both the gateway's.
// Two ids of one space that differ name two messages; ids of two spaces say nothing about each other.
func SameRefSpace(a, b string) bool {
	return strings.HasPrefix(a, "om_") == strings.HasPrefix(b, "om_")
}

// Chat is the chat a Lark thread names: lark-cli's "larkcli:chat:<oc_…>[:…]" or the gateway's "chat:<feed>" and
// "chat:<account>:<feed>"; "" for anything else.
func Chat(thread string) string {
	if chat := outboundvoice.MessageTarget(thread); chat != "" {
		return chat
	}
	if feed, ok := outboundvoice.LarkChatFeed(thread); ok {
		return feed
	}
	return ""
}

// Forms are the ways a ledger row's destination value may name a chat: the value itself, then the chat it names as a
// thread (Chat) when that is another string. Space around the value is dropped; an empty value has none.
func Forms(value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	out := []string{value}
	if chat := Chat(value); chat != "" && chat != value {
		out = append(out, chat)
	}
	return out
}
