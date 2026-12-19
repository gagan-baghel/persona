package imessage

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
)

// Drive the same JSON-lines handshake and namespace dispatch the node uses.
func connect(t *testing.T, program ext.Program) func(string, string) (json.RawMessage, *ext.Error) {
	t.Helper()
	client, server := net.Pipe()
	if err := client.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- ext.Serve(t.Context(), server, server, program) }()
	t.Cleanup(func() {
		client.Close()
		defer server.Close()
		if err := <-done; err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
	enc, dec := json.NewEncoder(client), json.NewDecoder(client)
	return func(method, params string) (json.RawMessage, *ext.Error) {
		t.Helper()
		if err := enc.Encode(map[string]any{"id": "1", "method": method, "params": json.RawMessage(params)}); err != nil {
			t.Fatal(err)
		}
		var reply struct {
			Result json.RawMessage
			Error  *ext.Error
		}
		if err := dec.Decode(&reply); err != nil {
			t.Fatal(err)
		}
		return reply.Result, reply.Error
	}
}

const selected = `{"protocol":1,"extension":{"id":"imessage","version":"1.0.0"},"config":{"machines":["mac"]}}`

func TestNodeAdmission(t *testing.T) {
	for _, tc := range []struct{ name, os, init string }{
		{"not Darwin", "linux", selected},
		{"another program", "darwin", strings.Replace(selected, "imessage", "other", 1)},
		{"no Mac", "darwin", strings.Replace(selected, `"mac"`, "", 1)},
		{"empty Mac", "darwin", strings.Replace(selected, `"mac"`, `" "`, 1)},
		{"two Macs", "darwin", strings.Replace(selected, `"mac"`, `"mac","second"`, 1)},
		{"network", "darwin", `{"granted":{"network":["example.com"]},` + selected[1:]},
		{"hub token", "darwin", `{"hub":{"token":"example"},` + selected[1:]},
		{"secret", "darwin", `{"secrets":{"key":"example"},` + selected[1:]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := connect(t, nodeProgram(tc.os, func() (*reader.Reader, error) {
				t.Error("opened reader before admission")
				return nil, os.ErrPermission
			}))
			if raw, err := call("initialize", tc.init); err == nil || len(raw) != 0 {
				t.Fatalf("initialized: %s %v", raw, err)
			}
			if raw, err := call("connector.list", "{}"); err == nil || err.Code != "not_initialized" || len(raw) != 0 {
				t.Fatalf("reader usable after refusal: %s %v", raw, err)
			}
		})
	}
}

func macCall(t *testing.T, sqlite string) func(string, string) (json.RawMessage, *ext.Error) {
	t.Helper()
	r := reader.New("reader/testdata/home", sqlite, "launchd", "/Applications/Example.app")
	call := connect(t, nodeProgram("darwin", func() (*reader.Reader, error) { return r, nil }))
	raw, err := call("initialize", selected)
	var init struct{ ID, Version string }
	if err != nil || json.Unmarshal(raw, &init) != nil || init.ID != reader.ID || init.Version != "1.0.0" {
		t.Fatalf("initialize: %s %v", raw, err)
	}
	return call
}

func TestNodeReadsAndResumes(t *testing.T) {
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("requires sqlite3 with -json")
	}
	call := macCall(t, sqlite)
	for _, tc := range []struct{ method, args string }{
		{"connector.send", `{"id":"imessage"}`},
		{"files.read", `{"path":"chat.db"}`},
		{"connector.chats", `{"id":"other"}`},
		{"connector.chats", `{"id":"imessage","keep":"unknown"}`},
		{"connector.changes", `{"id":"imessage","keep":"all"}`},
		{"connector.search", `{"id":"imessage","query":"example"}`},
	} {
		if raw, err := call(tc.method, tc.args); err == nil || len(raw) != 0 {
			t.Errorf("%s allowed: %s %v", tc.method, raw, err)
		}
	}
	raw, failure := call("connector.chats", `{"id":"imessage","limit":2}`)
	var chats reader.ChatsPage
	if failure != nil || json.Unmarshal(raw, &chats) != nil || len(chats.Chats) != 2 || !chats.More {
		t.Fatalf("owner page: %s %v", raw, failure)
	}
	raw, failure = call("connector.older", `{"id":"imessage","chat":"imessage-000000000000"}`)
	if failure == nil || failure.Code != "no_chat" || len(raw) != 0 {
		t.Fatalf("unknown chat: %s %v", raw, failure)
	}
	raw, failure = call("connector.search", `{"id":"imessage","query":"example.com","keep":"contacts","days":36500}`)
	var hits struct{ Hits []reader.Hit }
	if failure != nil || json.Unmarshal(raw, &hits) != nil || len(hits.Hits) == 0 {
		t.Fatalf("search: %s %v", raw, failure)
	}
	raw, failure = call("connector.changes", `{"id":"imessage","cursor":"17","keep":"contacts"}`)
	var page reader.ChangesPage
	if failure != nil || json.Unmarshal(raw, &page) != nil || page.Next != "22" || len(page.Batches) != 1 || len(page.Batches[0].Messages) != 2 {
		t.Fatalf("resume: %s %v", raw, failure)
	}
	restarted := macCall(t, sqlite)
	raw, failure = restarted("connector.changes", `{"id":"imessage","cursor":"22","keep":"contacts"}`)
	var next reader.ChangesPage
	if failure != nil || json.Unmarshal(raw, &next) != nil || next.Next != page.Next || len(next.Batches) != 0 {
		t.Fatalf("replayed checkpoint: %s %v", raw, failure)
	}
}

func TestNodePermissionDenied(t *testing.T) {
	denied := filepath.Join(t.TempDir(), "sqlite3")
	if err := os.WriteFile(denied, []byte("#!/bin/sh\necho 'authorization denied' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	call := macCall(t, denied)
	raw, failure := call("connector.list", "{}")
	var list struct{ Connectors []reader.Status }
	if failure != nil || json.Unmarshal(raw, &list) != nil || len(list.Connectors) != 1 || list.Connectors[0].State != reader.StateNoPermission ||
		!strings.Contains(strings.Join(list.Connectors[0].Guide, " "), "/Applications/Example.app") {
		t.Fatalf("denial guide: %s %v", raw, failure)
	}
	raw, failure = call("connector.changes", `{"id":"imessage","cursor":"17","keep":"contacts"}`)
	if len(raw) != 0 || failure == nil || failure.Code != "no_permission" || failure.Message == "" {
		t.Fatalf("denied read: %s %v", raw, failure)
	}
}
