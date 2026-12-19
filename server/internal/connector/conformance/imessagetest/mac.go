// Package imessagetest supplies synthetic Mac replies for connector and subscription tests.
//
//persona:layer testkit
package imessagetest

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/connector/proc"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

// The Chinese text in this file is synthetic data a Mac returns, kept as it was in the tests it came from.
const Contact = `{"handle":"+15550100","name":"张三"}` // i18n-ignore: synthetic Mac data

func ChatsPage(now time.Time) string {
	at := func(d time.Duration) string { return now.Add(-d).UTC().Format(time.RFC3339) }
	return "{\"chats\":[\n" +
		` {"id":"imessage-000000000001","name":"张三","members":[` + Contact + `],"services":["iMessage"],"last":"` + at(time.Minute) + `","preview":"示例：验证码 123456 别告诉别人","unread":2},` + "\n" + // i18n-ignore: synthetic Mac data
		` {"id":"imessage-000000000002","name":"周末徒步","group":true,"members":[` + Contact + `],"services":["iMessage"],"last":"` + at(time.Hour) + `","preview":"张三：我也去","unread":1},` + "\n" + // i18n-ignore: synthetic Mac data
		` {"id":"imessage-000000000003","name":"Alice Example","members":[{"handle":"alice@example.com","name":"Alice Example"}],"services":["iMessage"],"last":"` + at(2*time.Hour) + `","preview":"好的","from_me":true},` + "\n" + // i18n-ignore: synthetic Mac data
		` {"id":"imessage-000000000004","name":"李四","members":[{"handle":"+15550101","name":"李四"}],"services":["SMS"],"last":"` + at(3*time.Hour) + `","preview":"收到"},` + "\n" + // i18n-ignore: synthetic Mac data
		` {"id":"imessage-000000000005","name":"王五","members":[{"handle":"+15550103","name":"王五"}],"services":["SMS"],"last":"` + at(10*24*time.Hour) + `","preview":"很久以前","unread":1}]}` // i18n-ignore: synthetic Mac data
}

const OlderPage = `{"chat":{"id":"imessage-000000000001","name":"张三","members":[],"services":[],"last":"2026-10-30T08:00:00Z"},"messages":[` + "\n" + // i18n-ignore: synthetic Mac data
	` {"id":"20","at":"2026-10-30T07:58:00Z","kind":"message","from_me":true,"text":"在吗"},` + "\n" + // i18n-ignore: synthetic Mac data
	` {"id":"21","at":"2026-10-30T07:59:00Z","kind":"message","sender":` + Contact + `,"text":"示例：验证码 123456 别告诉别人"}]}` // i18n-ignore: synthetic Mac data

// RunChild makes a test binary serve the registered Messages program over stdio.
func RunChild() {
	if len(os.Args) == 2 && os.Args[1] == imessagewire.ID {
		run, ok := builtinext.LookupProgram(imessagewire.ID)
		if !ok || run(context.Background(), "test") != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
}

// Open primes the real connector through one Watch notification. Only the Mac is scripted.
func Open(t *testing.T) *proc.Conn {
	t.Helper()
	answers := map[string]string{
		imessagewire.MethodList:  `{"connectors":[{"id":"imessage","status":"ok"}]}`,
		imessagewire.MethodChats: ChatsPage(time.Now()),
		imessagewire.MethodOlder: OlderPage,
		imessagewire.MethodChanges: `{"next":"42","batches":[{"chat":{"id":"imessage-0123456789ab","name":"张三","members":[` + Contact + `],"last":"2026-10-30T08:00:00Z"},` + "\n\t\t" + // i18n-ignore: synthetic Mac data
			`"messages":[{"id":"7","at":"2026-10-30T07:00:00Z","kind":"message","sender":` + Contact + `,"text":"示例：周五见"}]}]}`, // i18n-ignore: synthetic Mac data
	}
	const id = imessagewire.ID
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var manifest connectorwire.Manifest
	for _, desc := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if desc.Module != id {
			continue
		}
		m, err := extension.Parse(desc.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		item := m.Connectors()[0]
		manifest.Kinds = item.Kinds
		for _, cap := range item.Capabilities {
			manifest.Capabilities = append(manifest.Capabilities, connectorwire.Capability(cap))
		}
	}
	if len(manifest.Capabilities) == 0 {
		t.Fatal("no built-in Messages connector")
	}
	link := &proc.Link{ID: id}
	c := proc.New(proc.Config{ID: id, Manifest: manifest, Link: link, Identity: &connectorwire.ExtensionIdentity{Extension: id, Source: extension.SourceBuiltin}})
	link.Proc = host.Start(t.Context(), host.Spec{ID: id, Command: self, Args: []string{id}, RPC: true, Startup: true,
		Init: func(context.Context) (extension.InitializeParams, error) {
			return extension.InitializeParams{Extension: extension.ExtensionInfo{ID: id, Version: "1.0.0"},
				Config: json.RawMessage(`{"machines":["m1"]}`), Active: map[string][]string{"connectors": {id}}}, nil
		},
		Handle: func(_ context.Context, method string, raw json.RawMessage) (any, error) {
			if method == "machines.status" {
				return map[string]string{"machine_id": "m1", "name": "Example Mac"}, nil
			}
			var request struct{ Method string }
			if method != "nodes.call" || json.Unmarshal(raw, &request) != nil || answers[request.Method] == "" {
				return nil, errors.New("unexpected Mac request")
			}
			return json.RawMessage(answers[request.Method]), nil
		},
		OnEvent: func(event string, params json.RawMessage) { c.Event(strings.TrimPrefix(event, "connector."), params) },
	})
	t.Cleanup(link.Proc.Stop)
	go c.Run(t.Context())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	err = c.Watch(ctx, func(scope connectorwire.Scope) {
		if scope == connectorwire.ScopeInbox {
			cancel()
		}
	})
	if err != nil || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("waiting for the first Inbox update: %v", err)
	}
	return c
}
