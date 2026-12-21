// Package imessagewire defines the host's Messages settings, Mac RPCs and owner pages.
package imessagewire

import (
	"context"
	"encoding/json"
	"errors"
)

// ID is the connector's id: the key in manager.json, the node RPCs' "id".
const ID = "imessage"

// Config is manager.json's "imessage".
type Config struct {
	// Machine is the Mac whose Messages are read: one only (Macs with the same Apple ID hold the same messages).
	Machine string `json:"machine,omitempty"`
}

// Configured says whether the hub should run the connector at all.
func (c *Config) Configured() bool { return c != nil && c.Machine != "" }

// Why the Mac could not be asked (Caller's errors, errors.Is); ErrNoPermission and ErrNoChat come from the Mac.
var (
	ErrOffline    = errors.New("the Mac is offline")
	ErrNodeTooOld = errors.New("the Mac's personad is too old")
	// ErrNoPermission: macOS does not let this process read the Messages data (Full Disk Access).
	ErrNoPermission = errors.New("no permission to read the Messages data")
	// ErrNoChat: no conversation has that id.
	ErrNoChat = errors.New("no such conversation")
	// ErrReaderNotRunning: the Mac's Messages reader program is not running yet (the node answers the reader RPC with
	// the plugin code "not_running"); the routes map it to the reader-starting state and HTTP 502.
	ErrReaderNotRunning = errors.New("the Messages reader is not running on the Mac")
)

// CodeReaderNotRunning is the node RPC error code a not-yet-running reader program answers with (the node plugin
// host's pluginNotRunning code). The manager maps it to ErrReaderNotRunning before the generic call wrap.
const CodeReaderNotRunning = "not_running"

// CodeNotHanded is the nodes.call error code the manager answers for id imessage content reads (connector.chats,
// .older, .changes, .search) while "Hand to Persona" is off for the official Messages package — the stored
// imessage.ai choice is off or Inbox visibility blocks the source. The registry hold already keeps the package's
// connector switched off (no loop, tools, Inbox, knowledge base or catalog); this gate is the second, host-enforced
// boundary so the package cannot read message bodies through nodes.call even if it calls directly. connector.list
// (the status read) stays allowed. The package treats not_handed as the built-in treated Hand to Persona off.
const CodeNotHanded = "not_handed"

// Caller asks the Mac's node: method with params, the result decoded into out.
type Caller func(ctx context.Context, method string, params, out any) error

// Detail is the status with what the app needs to fix it: the steps on the Mac, and how its node runs.
type Detail struct {
	Machine string   `json:"machine"`
	Status  string   `json:"status"`
	Error   string   `json:"error,omitempty"`
	Guide   []string `json:"guide,omitempty"`
	Via     string   `json:"via,omitempty"` // ssh | launchd
	// AI: "Hand to Persona" is on (the knowledge base, the inbox, the assistant's tools).
	AI bool `json:"ai"`
}

// LocalConnector answers the hub's connector.* RPCs (connector.list, .chats, .older, .changes, .search) on the node:
// what the Messages data on this computer holds, read-only.
type LocalConnector func(ctx context.Context, method string, params json.RawMessage) (any, error)

// OwnerPages is the host route adapter for both providers. Only the owner's
// Messages view can omit keep. The package connector never gets this caller.
type OwnerPages struct {
	call    Caller
	refresh func()
}

func NewOwnerPages(call Caller, refresh func()) OwnerPages {
	return OwnerPages{call: call, refresh: refresh}
}

func (p OwnerPages) Chats(ctx context.Context, limit int, before string) (ChatsPage, error) {
	var page ChatsPage
	err := p.read(ctx, MethodChats, map[string]any{"id": ID, "limit": limit, "before": before}, &page)
	return page, err
}

func (p OwnerPages) Messages(ctx context.Context, chat string, limit int, before string) (MessagesPage, error) {
	if !ValidChat(chat) {
		return MessagesPage{}, ErrNoChat
	}
	var page MessagesPage
	err := p.read(ctx, MethodOlder, map[string]any{"id": ID, "chat": chat, "limit": limit, "before": before}, &page)
	return page, err
}

func (p OwnerPages) read(ctx context.Context, method string, params, out any) error {
	err := p.call(ctx, method, params, out)
	if errors.Is(err, ErrNoPermission) || errors.Is(err, ErrNodeTooOld) || errors.Is(err, ErrOffline) {
		p.refresh()
	}
	return err
}

func (p OwnerPages) ChatsPage(ctx context.Context, limit int, before string) (any, error) {
	return p.Chats(ctx, limit, before)
}

func (p OwnerPages) MessagesPage(ctx context.Context, chat string, limit int, before string) (any, error) {
	return p.Messages(ctx, chat, limit, before)
}
