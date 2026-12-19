package imessagewire

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"time"
)

func TestValidChat(t *testing.T) {
	cases := []struct {
		id   string
		want bool
	}{
		{"imessage-0123456789ab", true},   // exactly 12 lowercase hex characters
		{"imessage-0123456789AB", false},  // uppercase hex is not the reader's id alphabet
		{"imessage-0123456789a", false},   // 11 hex characters
		{"imessage-0123456789abc", false}, // 13 hex characters
		{"other-0123456789ab", false},     // another prefix
		{"", false},                       // empty
		{"imessage-ffffffffffff", true},   // every allowed letter
		{"imessage-0123456789ag", false},  // g is not hex
		{"imessage--0123456789a", false},  // a missing character after the prefix
	}
	for _, tc := range cases {
		if got := ValidChat(tc.id); got != tc.want {
			t.Errorf("ValidChat(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func mustMarshal(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal %T: %v", v, err)
	}
	return string(raw)
}

func TestReaderJSONGolden(t *testing.T) {
	// fixedUTC is the same instant in every golden: the shapes carry time.Time and the wire format is RFC 3339 UTC.
	// It stays local to this test: the reader contract adds no package-level variable (slice acceptance).
	fixedUTC := time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)
	chatsPage := ChatsPage{
		Chats: []Chat{{
			ID:       "imessage-0123456789ab",
			Name:     "周末徒步",
			Group:    true,
			Members:  []Person{{Handle: "+15550102", Name: "李四"}, {Handle: "+15550100", Name: "张三"}},
			Services: []string{"iMessage", "SMS"},
			Last:     fixedUTC,
			Preview:  "你把+15550102加进了群聊",
			FromMe:   true,
			Unread:   3,
		}},
		More:   true,
		Before: "1793347200.imessage-0123456789ab",
	}
	wantChats := `{"chats":[{"id":"imessage-0123456789ab","name":"周末徒步","group":true,"members":[{"handle":"+15550102","name":"李四"},{"handle":"+15550100","name":"张三"}],"services":["iMessage","SMS"],"last":"2026-10-30T08:00:00Z","preview":"你把+15550102加进了群聊","from_me":true,"unread":3}],"more":true,"before":"1793347200.imessage-0123456789ab"}`
	if got := mustMarshal(t, chatsPage); got != wantChats {
		t.Errorf("ChatsPage JSON:\n got %s\nwant %s", got, wantChats)
	}

	messagesPage := MessagesPage{
		Chat: Chat{
			ID:       "imessage-0123456789ab",
			Name:     "周末徒步",
			Group:    true,
			Members:  []Person{{Handle: "+15550102", Name: "李四"}},
			Services: []string{"iMessage"},
			Last:     fixedUTC,
		},
		Messages: []Message{{
			ID:          "42",
			At:          fixedUTC,
			Kind:        "message",
			FromMe:      true,
			Sender:      &Person{Handle: "+15550102", Name: "李四"},
			Text:        "明天十点见",
			Service:     "iMessage",
			Attachments: []Attachment{{Kind: "image", Name: "photo.jpg", Mime: "image/jpeg", Size: 2048}},
			ReplyTo:     "周五下午三点见",
			Edited:      true,
			Unsent:      true,
			Unread:      true,
			Undecoded:   true,
		}},
		More:   true,
		Before: "1793347200.41",
	}
	wantMessages := `{"chat":{"id":"imessage-0123456789ab","name":"周末徒步","group":true,"members":[{"handle":"+15550102","name":"李四"}],"services":["iMessage"],"last":"2026-10-30T08:00:00Z"},"messages":[{"id":"42","at":"2026-10-30T08:00:00Z","kind":"message","from_me":true,"sender":{"handle":"+15550102","name":"李四"},"text":"明天十点见","service":"iMessage","attachments":[{"kind":"image","name":"photo.jpg","mime":"image/jpeg","size":2048}],"reply_to":"周五下午三点见","edited":true,"unsent":true,"unread":true,"undecoded":true}],"more":true,"before":"1793347200.41"}`
	if got := mustMarshal(t, messagesPage); got != wantMessages {
		t.Errorf("MessagesPage JSON:\n got %s\nwant %s", got, wantMessages)
	}

	readerList := ReaderList{Connectors: []ReaderEntry{{
		ID: ReaderID(ID),
		ReaderStatus: ReaderStatus{
			State: ReaderStateNoPermission,
			Error: ReaderError("macOS 不让 Persona 读这条数据"),
			Guide: []string{"打开系统设置 › 隐私与安全性 › 完全磁盘访问权限", "勾选 Persona"},
			Via:   "ssh",
		},
	}}}
	wantList := `{"connectors":[{"id":"imessage","status":"no_permission","error":"macOS 不让 Persona 读这条数据","guide":["打开系统设置 › 隐私与安全性 › 完全磁盘访问权限","勾选 Persona"],"via":"ssh"}]}`
	if got := mustMarshal(t, readerList); got != wantList {
		t.Errorf("ReaderList JSON:\n got %s\nwant %s", got, wantList)
	}
}

func TestReaderStateValid(t *testing.T) {
	for _, s := range []ReaderState{ReaderStateOK, ReaderStateNotConfigured, ReaderStateNoPermission, ReaderStateError} {
		if !s.Valid() {
			t.Errorf("ReaderState %q should be Valid", s)
		}
	}
	// The reader's closed set is the four states it emits; the hub connector has more states (starting, disabled, …)
	// that this reader never sends, and an empty or unknown value must not validate.
	for _, s := range []ReaderState{"", "starting", "disabled", "not_signed_in", "NO_PERMISSION", "mystery"} {
		if s.Valid() {
			t.Errorf("ReaderState %q should not be Valid", s)
		}
	}
}

// TestReaderTypedFieldsWireBytes proves the named field types (ReaderState, ReaderID, ReaderError) keep the exact JSON
// the plain-string fields had: the golden strings in TestReaderJSONGolden are unchanged, a marshal -> unmarshal ->
// marshal round trip is byte-stable, and the same bytes decode into the old plain-string shape with equal values.
func TestReaderTypedFieldsWireBytes(t *testing.T) {
	want := `{"connectors":[{"id":"imessage","status":"no_permission","error":"macOS 不让 Persona 读这条数据","guide":["打开系统设置 › 隐私与安全性 › 完全磁盘访问权限","勾选 Persona"],"via":"ssh"}]}`
	entry := ReaderEntry{
		ID: ReaderID(ID),
		ReaderStatus: ReaderStatus{
			State: ReaderStateNoPermission,
			Error: ReaderError("macOS 不让 Persona 读这条数据"),
			Guide: []string{"打开系统设置 › 隐私与安全性 › 完全磁盘访问权限", "勾选 Persona"},
			Via:   "ssh",
		},
	}
	raw, err := json.Marshal(ReaderList{Connectors: []ReaderEntry{entry}})
	if err != nil {
		t.Fatalf("marshal typed list: %v", err)
	}
	if string(raw) != want {
		t.Fatalf("typed fields changed the JSON bytes:\n got %s\nwant %s", raw, want)
	}

	// Round trip through the typed contract: the decoded values keep their named types and remarshal identically.
	var again ReaderList
	if err := json.Unmarshal(raw, &again); err != nil {
		t.Fatalf("unmarshal typed list: %v", err)
	}
	againRaw, err := json.Marshal(again)
	if err != nil {
		t.Fatalf("remarshal typed list: %v", err)
	}
	if string(againRaw) != want {
		t.Fatalf("round trip changed the JSON bytes:\n got %s\nwant %s", againRaw, want)
	}
	got := again.Connectors[0]
	if got.ID != ReaderID(ID) || got.State != ReaderStateNoPermission ||
		got.Error != ReaderError("macOS 不让 Persona 读这条数据") || !got.State.Valid() {
		t.Fatalf("round-trip values wrong: %+v", got)
	}

	// The pre-typing shape (plain strings) decodes the very same bytes to the same wire values.
	var legacy struct {
		Connectors []struct {
			ID    string   `json:"id"`
			State string   `json:"status"`
			Error string   `json:"error"`
			Guide []string `json:"guide"`
			Via   string   `json:"via"`
		} `json:"connectors"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		t.Fatalf("unmarshal legacy shape: %v", err)
	}
	l := legacy.Connectors[0]
	if l.ID != string(got.ID) || l.State != string(got.State) || l.Error != string(got.Error) ||
		len(l.Guide) != len(got.Guide) || l.Via != got.Via {
		t.Fatalf("legacy plain-string decode differs from typed decode: %+v vs %+v", l, got)
	}
}

func TestZeroValuesOmitOmitempty(t *testing.T) {
	cases := []struct {
		name string
		v    any
		want string
	}{
		{"Message", Message{}, `{"id":"","at":"0001-01-01T00:00:00Z","kind":""}`},
		{"Chat", Chat{}, `{"id":"","name":"","members":null,"services":null,"last":"0001-01-01T00:00:00Z"}`},
		{"ChatsPage", ChatsPage{}, `{"chats":null}`},
		{"MessagesPage", MessagesPage{}, `{"chat":{"id":"","name":"","members":null,"services":null,"last":"0001-01-01T00:00:00Z"},"messages":null}`},
		{"ReaderEntry", ReaderEntry{}, `{"id":"","status":""}`},
		{"ReaderList", ReaderList{}, `{"connectors":null}`},
		{"Attachment", Attachment{}, `{"kind":""}`},
		{"Person", Person{}, `{"handle":""}`},
	}
	for _, tc := range cases {
		if got := mustMarshal(t, tc.v); got != tc.want {
			t.Errorf("%s zero JSON:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

// TestReaderContractAddsNoPackageLevelState holds the slice acceptance for the reader contract's own files: they add
// no package-level variable (mutable package state) and no regexp/lazyre. The fixed golden instant is local to
// TestReaderJSONGolden, and ValidChat checks its hex alphabet with a strings loop. Package-level constants and types
// are the contract's intended shape; the pre-existing error sentinels in imessagewire.go predate this slice and are
// not scanned here.
//
// The two files are opened by their package-relative names: `go test` runs the test binary with the package
// directory as its working directory. Deriving the directory from runtime.Caller is wrong under -trimpath, which
// rewrites the recorded source paths to the module path (check-fast and the server CI set GOFLAGS=-trimpath), so
// the joined reader.go would be a nonexistent module-relative path.
func TestReaderContractAddsNoPackageLevelState(t *testing.T) {
	fset := token.NewFileSet()
	for _, name := range []string{"reader.go", "reader_test.go"} {
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s from the package test working directory: %v", name, err)
		}
		if file.Name.Name != "imessagewire" {
			t.Fatalf("%s parsed package %q, want imessagewire (the test working directory is the package dir)", name, file.Name.Name)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			if path == "regexp" || strings.HasSuffix(path, "/internal/lazyre") {
				t.Errorf("%s imports %s; the reader contract validates ids with a strings loop, not regexp/lazyre", name, path)
			}
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			t.Errorf("%s declares a package-level var at %s; keep reader state local to its test/function or use a const",
				name, fset.Position(gen.Pos()))
		}
	}
}
