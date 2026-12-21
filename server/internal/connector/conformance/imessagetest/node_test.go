package imessagetest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	standard "github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/proto"
)

const messagesHome = "../../../../extensions/imessage/reader/testdata/home"

func fixtureSQLite(t *testing.T) string {
	t.Helper()
	sqlite, err := exec.LookPath("sqlite3")
	if err == nil {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, sqlite, "-json", ":memory:", "SELECT 1 AS n").Output()
		if err == nil && bytes.Contains(out, []byte(`"n"`)) {
			return sqlite
		}
	}
	if os.Getenv("PERSONA_IMESSAGE_PARITY_OUT") != "" {
		t.Fatal("the parity writer needs sqlite3 >= 3.33 with -json on PATH")
	}
	t.Skip("sqlite3 with -json is required for the synthetic Messages home")
	return ""
}

func fixture(t *testing.T) *reader.Reader {
	t.Helper()
	return reader.New(messagesHome, fixtureSQLite(t), "ssh", "")
}

func TestLocalConnectorsOnlyOnAMac(t *testing.T) {
	ctx := context.Background()
	res, err := standard.ServeReader(ctx, nil, "connector.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(res); string(raw) != `{"connectors":[]}` {
		t.Errorf("list = %s", raw)
	}
	if _, err := standard.ServeReader(ctx, nil, "connector.chats", json.RawMessage(`{"id":"imessage"}`)); err == nil {
		t.Error("chats off a Mac")
	}
	if _, err := standard.ServeReader(ctx, reader.New(t.TempDir(), "", "launchd", ""), "connector.chats", json.RawMessage(`{"id":"github"}`)); err == nil {
		t.Error("a connector this node does not have")
	}
}

// Without Full Disk Access the list says so with the steps, and a read fails with no_permission.
func TestLocalConnectorWithoutPermission(t *testing.T) {
	ctx := context.Background()
	denied := filepath.Join(t.TempDir(), "sqlite3")
	_ = os.WriteFile(denied, []byte("#!/bin/sh\necho 'Error: in prepare, authorization denied (23)' >&2\nexit 1\n"), 0o755)
	r := reader.New(messagesHome, denied, "ssh", "")
	res, err := standard.ServeReader(ctx, r, "connector.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res)
	var list struct {
		Connectors []struct {
			ID     string   `json:"id"`
			Status string   `json:"status"`
			Guide  []string `json:"guide"`
			Via    string   `json:"via"`
		} `json:"connectors"`
	}
	_ = json.Unmarshal(raw, &list)
	if len(list.Connectors) != 1 || list.Connectors[0].ID != "imessage" || list.Connectors[0].Status != "no_permission" ||
		len(list.Connectors[0].Guide) != 3 || list.Connectors[0].Via != "ssh" {
		t.Errorf("list = %s", raw)
	}
	for _, tc := range []struct{ method, params string }{
		{"connector.older", `{"id":"imessage","chat":"imessage-000000000000"}`},
		{"connector.changes", `{"id":"imessage","cursor":"17","keep":"contacts"}`},
	} {
		result, err := standard.ServeReader(ctx, r, tc.method, json.RawMessage(tc.params))
		var re *ext.Error
		if result != nil || !errors.As(err, &re) || re.Code != proto.CodeNoPermission {
			t.Errorf("%s returned data or a cursor without permission: %v %v", tc.method, result, err)
		}
	}
}

func TestLocalConnectorReadsMessages(t *testing.T) {
	ctx := context.Background()
	r := fixture(t)
	res, err := standard.ServeReader(ctx, r, "connector.chats", json.RawMessage(`{"id":"imessage","limit":2}`))
	if err != nil {
		t.Fatal(err)
	}
	chats := res.(reader.ChatsPage)
	if len(chats.Chats) != 2 || !chats.More || chats.Before == "" {
		t.Fatalf("chats = %+v", chats)
	}
	res, err = standard.ServeReader(ctx, r, "connector.older", json.RawMessage(`{"id":"imessage","chat":"`+chats.Chats[0].ID+`","limit":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if page := res.(reader.MessagesPage); len(page.Messages) != 3 || !page.More || page.Chat.ID != chats.Chats[0].ID {
		t.Errorf("older = %+v", page)
	}
	_, err = standard.ServeReader(ctx, r, "connector.older", json.RawMessage(`{"id":"imessage","chat":"imessage-000000000000"}`))
	var re *ext.Error
	if !errors.As(err, &re) || re.Code != proto.CodeNoChat {
		t.Errorf("unknown chat = %v", err)
	}

	// What goes to Persona: changes after a cursor (the first from days back), and a search.
	res, err = standard.ServeReader(ctx, r, "connector.changes", json.RawMessage(`{"id":"imessage","days":4000,"limit":100}`))
	if err != nil {
		t.Fatal(err)
	}
	if changes := res.(reader.ChangesPage); len(changes.Batches) != 4 || changes.Next != "22" {
		t.Errorf("changes = %d batches, next %q", len(changes.Batches), changes.Next)
	}
	res, err = standard.ServeReader(ctx, r, "connector.search", json.RawMessage(`{"id":"imessage","query":"周五","days":4000}`))
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(res); !strings.Contains(string(raw), "示例消息：周五下午三点见") {
		t.Errorf("search = %s", raw)
	}
}

func TestLocalConnectorValidation(t *testing.T) {
	// Unknown method and malformed JSON params must return *ext.Error; huge days must not overflow.
	ctx := context.Background()
	r := fixture(t)
	for _, tc := range []struct{ method, params string }{
		{"connector.unknown", `{"id":"imessage"}`},
		{"connector.chats", `{"id":"imessage"`},
	} {
		_, err := standard.ServeReader(ctx, r, tc.method, json.RawMessage(tc.params))
		var re *ext.Error
		if !errors.As(err, &re) {
			t.Fatalf("%s(%s): err=%T (%v), want *ext.Error", tc.method, tc.params, err, err)
		}
	}
	res, err := standard.ServeReader(ctx, r, "connector.changes", json.RawMessage(`{"id":"imessage","days":200000000,"limit":100}`))
	if err != nil || len(res.(reader.ChangesPage).Batches) != 4 {
		t.Fatalf("huge days changes = %+v, err=%v", res, err)
	}
}

// Exercise the same reader pages with the host's independent decoder. Re-encoding catches
// dropped fields, cursor changes and differences between empty and absent lists.
func TestReaderPagesMatchHostContract(t *testing.T) {
	r := fixture(t)
	check := func(page, host any) {
		t.Helper()
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, host); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(host)
		if err != nil || !bytes.Equal(raw, got) {
			t.Fatalf("%T changed in the host: %s -> %s (%v)", page, raw, got, err)
		}
	}
	ctx := t.Context()
	check(r.Status(ctx), &imessagewire.ReaderStatus{})
	chats, err := r.Chats(ctx, 2, "", imessagewire.KeepAll)
	if err != nil || len(chats.Chats) != 2 || !chats.More || chats.Before == "" {
		t.Fatalf("chats = %+v, %v", chats, err)
	}
	check(chats, &imessagewire.ChatsPage{})
	for _, ch := range chats.Chats {
		id := string(ch.ID)
		if !imessagewire.ValidChat(id) {
			t.Fatalf("host rejected conversation ID %q", id)
		}
		page, err := r.Messages(ctx, id, 2, "", imessagewire.KeepAll)
		if err != nil {
			t.Fatal(err)
		}
		check(page, &imessagewire.MessagesPage{})
	}
}
