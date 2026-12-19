package reader

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// sqlite3WithJSON is the sqlite3 on PATH when it can print JSON rows: the reader asks it for "-json", which SQLite
// has since 3.33 (macOS's own from macOS 12 on). Elsewhere — an old install, a container — the tests that read the
// fixture skip instead of failing on an option it does not know.
func sqlite3WithJSON(t *testing.T) string {
	t.Helper()
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("no sqlite3 here (macOS has one): run these on a Mac")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, sqlite, "-json", ":memory:", "SELECT 1 AS n").CombinedOutput()
	if err != nil || !strings.Contains(string(out), `"n"`) {
		t.Skipf("sqlite3 at %s has no -json (SQLite 3.33 or newer; macOS's own has it): %s", sqlite, strings.TrimSpace(string(out)))
	}
	return sqlite
}

// fixture reads testdata/home: a made-up Mac home with Messages' chat.db and an address book (testdata/gen/make.py),
// every row synthetic. It needs the sqlite3 command line, which macOS has; elsewhere the test is skipped.
func fixture(t *testing.T) *Reader {
	t.Helper()
	return &Reader{home: "testdata/home", sqlitePath: sqlite3WithJSON(t), via: "ssh"}
}

func TestChatsAreConversationsNewestFirst(t *testing.T) {
	r := fixture(t)
	ctx := context.Background()
	page, err := r.Chats(ctx, 50, "", "")
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ name, preview string }
	var got []row
	for _, c := range page.Chats {
		got = append(got, row{c.Name, c.Preview})
	}
	want := []row{
		{"张三", "👍 好的 🎉"},                    // iMessage and SMS chats of one person: one conversation
		{"12345", "【示例】验证码 123456，5 分钟内有效"}, // not in the contacts: the number
		{"李四、+15550102", "收到"},              // a group without a name: its members (the second contact saved without +1)
		{"周末徒步", "你把+15550102加进了群聊"},        // the newest line is the group's: not the tapback-free message before it
		{"Alice Example", "[语音]"},
	}
	if len(got) != len(want) || page.More {
		t.Fatalf("chats = %+v (more %v)", got, page.More)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("chat %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	zhang, hike := page.Chats[0], page.Chats[3]
	if strings.Join(zhang.Services, ",") != "SMS,iMessage" || zhang.Unread != 1 || zhang.Group || len(zhang.Members) != 1 ||
		zhang.Members[0] != (Person{Handle: "+15550100", Name: "张三"}) {
		t.Errorf("张三 = %+v", zhang)
	}
	if !hike.Group || hike.Unread != 1 || len(hike.Members) != 3 || !page.Chats[2].FromMe {
		t.Errorf("周末徒步 = %+v", hike)
	}
	if !zhang.Last.Equal(time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("last = %s", zhang.Last)
	}
	for _, c := range page.Chats {
		if !strings.HasPrefix(string(c.ID), "imessage-") || len(c.ID) != len("imessage-")+12 || strings.ContainsAny(string(c.ID[9:]), "+@") {
			t.Errorf("id %q", c.ID)
		}
	}

	// Two at a time: the same order, nothing twice, nothing missed.
	var paged []string
	before := ""
	for range 5 {
		p, err := r.Chats(ctx, 2, before, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range p.Chats {
			paged = append(paged, c.Name)
		}
		if !p.More {
			break
		}
		before = p.Before
	}
	if strings.Join(paged, "|") != "张三|12345|李四、+15550102|周末徒步|Alice Example" {
		t.Errorf("paged = %v", paged)
	}
}

func TestChatsKeepContactsPagination(t *testing.T) {
	r := fixture(t)
	ctx := context.Background()

	first, err := r.Chats(ctx, 2, "", KeepContacts)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Chats) != 2 || first.Chats[0].Name != "张三" || first.Chats[1].Name != "李四、+15550102" || !first.More {
		t.Fatalf("first page = %+v", first)
	}
	second, err := r.Chats(ctx, 2, first.Before, KeepContacts)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Chats) != 2 || second.Chats[0].Name != "周末徒步" || second.Chats[1].Name != "Alice Example" || second.More || second.Before != "" {
		t.Fatalf("second page = %+v", second)
	}

	var oneByOne []string
	before := ""
	for range 6 {
		p, err := r.Chats(ctx, 1, before, KeepContacts)
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Chats) != 1 {
			t.Fatalf("before %q returned %d chats (more=%v)", before, len(p.Chats), p.More)
		}
		oneByOne = append(oneByOne, p.Chats[0].Name)
		if !p.More {
			break
		}
		before = p.Before
	}
	if strings.Join(oneByOne, "|") != "张三|李四、+15550102|周末徒步|Alice Example" {
		t.Fatalf("one by one = %v", oneByOne)
	}

	home := t.TempDir()
	if err := os.CopyFS(home, os.DirFS("testdata/home")); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(home, "Library", "Messages", "chat.db")
	if err := os.Chmod(db, 0o600); err != nil {
		t.Fatal(err)
	}
	sql := `INSERT INTO handle (ROWID, id, service) VALUES (900, '99999', 'SMS');
INSERT INTO chat (ROWID, guid, style, chat_identifier, service_name, display_name) VALUES (900, 'SMS;-;99999', 45, '99999', 'SMS', '');
INSERT INTO message (ROWID, guid, text, handle_id, service, date, is_from_me, is_read, item_type, associated_message_type)
  VALUES (900, 'msg-900', 'OTP 654321', 900, 'SMS', 1000, 0, 0, 0, 0);
INSERT INTO chat_handle_join (chat_id, handle_id) VALUES (900, 900);
INSERT INTO chat_message_join (chat_id, message_id, message_date) VALUES (900, 900, 1000);`
	if out, err := exec.CommandContext(ctx, r.sqlitePath, db, sql).CombinedOutput(); err != nil {
		t.Fatalf("insert trailing unkept chat: %v: %s", err, out)
	}
	r2 := &Reader{home: home, sqlitePath: r.sqlitePath, via: "ssh"}
	trailing, err := r2.Chats(ctx, 4, "", KeepContacts)
	if err != nil {
		t.Fatal(err)
	}
	if len(trailing.Chats) != 4 || trailing.More || trailing.Before != "" {
		t.Fatalf("trailing unkept chats leaked More cursor: %+v", trailing)
	}
}

func TestMessagesOfAConversation(t *testing.T) {
	r := fixture(t)
	ctx := context.Background()
	chats, err := r.Chats(ctx, 50, "", "")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]string{}
	for _, c := range chats.Chats {
		byName[c.Name] = string(c.ID)
	}

	page, err := r.Messages(ctx, byName["张三"], 50, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if page.Chat.Name != "张三" || page.More {
		t.Fatalf("chat %+v more %v", page.Chat, page.More)
	}
	var texts []string
	for _, m := range page.Messages {
		texts = append(texts, m.Text)
	}
	// Oldest first, over SMS and iMessage; the tapback is not a message.
	want := []string{"示例：今天的快递到了吗", "到了，谢谢", "示例消息：周五下午三点见", "好的，我准时到", "", "改一下：三点半", "", "👍 好的 🎉"}
	if strings.Join(texts, "|") != strings.Join(want, "|") {
		t.Fatalf("texts = %q", texts)
	}
	m := page.Messages
	if m[0].Service != "SMS" || m[0].Sender == nil || m[0].Sender.Name != "张三" || m[0].FromMe || !m[1].FromMe || m[1].Sender != nil {
		t.Errorf("first two = %+v / %+v", m[0], m[1])
	}
	if m[3].ReplyTo != "示例消息：周五下午三点见" {
		t.Errorf("reply = %+v", m[3])
	}
	if len(m[4].Attachments) != 1 || m[4].Attachments[0] != (Attachment{Kind: "image", Name: "IMG_0001.HEIC", Mime: "image/heic", Size: 1234567}) {
		t.Errorf("photo = %+v", m[4])
	}
	if !m[5].Edited || !m[6].Unsent || !m[7].Unread || m[6].Unread {
		t.Errorf("edited / unsent / unread = %+v / %+v / %+v", m[5], m[6], m[7])
	}

	// Three at a time, back to the start.
	var paged []string
	before := ""
	for range 5 {
		p, err := r.Messages(ctx, byName["张三"], 3, before, "")
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range p.Messages {
			ids = append(ids, string(m.ID))
		}
		paged = append([]string{strings.Join(ids, ",")}, paged...)
		if !p.More {
			break
		}
		before = p.Before
	}
	if strings.Join(paged, "|") != "1,2|3,5,6|7,8,9" {
		t.Errorf("pages = %v", paged)
	}

	group, err := r.Messages(ctx, byName["周末徒步"], 50, "", "")
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, m := range group.Messages {
		who := "我"
		if m.Sender != nil {
			who = DisplayName(*m.Sender)
		}
		line := string(m.Kind) + " " + who + "：" + m.Text
		for _, a := range m.Attachments {
			line += " [" + string(a.Kind) + " " + a.Name + "]"
		}
		lines = append(lines, line)
	}
	wantLines := []string{
		"event 我：你把群名改成「周末徒步」",
		"message 李四：@张三 明天的示例会议改到十点",
		"message Alice Example：示例：带水和零食 [file 路线.pdf]",
		"message 张三：我也去",
		"event 我：你把+15550102加进了群聊",
	}
	if strings.Join(lines, "\n") != strings.Join(wantLines, "\n") {
		t.Errorf("group:\n%s", strings.Join(lines, "\n"))
	}

	code, err := r.Messages(ctx, byName["12345"], 50, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(code.Messages) != 3 || !code.Messages[0].At.Equal(time.Date(2017, 1, 1, 0, 0, 0, 0, time.UTC)) ||
		!code.Messages[1].Undecoded || code.Messages[1].Text != "" || code.Messages[2].Undecoded {
		t.Errorf("short code = %+v", code.Messages)
	}

	if _, err := r.Messages(ctx, "imessage-000000000000", 50, "", ""); !errors.Is(err, ErrNoChat) {
		t.Errorf("unknown id: %v", err)
	}
	for _, bad := range []string{"x", "1.x", "1;DROP TABLE message"} {
		if _, err := r.Messages(ctx, byName["张三"], 50, bad, ""); err == nil {
			t.Errorf("cursor %q accepted", bad)
		}
	}
}

func TestStatus(t *testing.T) {
	ctx := context.Background()
	if st := (&Reader{home: t.TempDir()}).Status(ctx); st.State != StateNotConfigured {
		t.Errorf("no Messages: %+v", st)
	}

	// What macOS's sqlite3 says when the process has no Full Disk Access.
	dir := t.TempDir()
	denied := filepath.Join(dir, "sqlite3")
	_ = os.WriteFile(denied, []byte("#!/bin/sh\necho 'Error: unable to open database \"chat.db\": unable to open database file' >&2\nexit 1\n"), 0o755)
	ssh := (&Reader{home: "testdata/home", sqlitePath: denied, via: "ssh"}).Status(ctx)
	if ssh.State != StateNoPermission || len(ssh.Guide) != 3 || !strings.Contains(ssh.Guide[1], "允许远程用户完全访问磁盘") {
		t.Errorf("ssh: %+v", ssh)
	}
	launchd := (&Reader{home: "testdata/home", sqlitePath: denied, via: "launchd", executable: "/opt/persona/personad"}).Status(ctx)
	if launchd.State != StateNoPermission || !strings.Contains(launchd.Guide[1], "/opt/persona/personad") {
		t.Errorf("launchd: %+v", launchd)
	}
	if _, err := (&Reader{home: "testdata/home", sqlitePath: denied}).Chats(ctx, 10, "", ""); !errors.Is(err, ErrNoPermission) {
		t.Errorf("chats without permission: %v", err)
	}

	if st := fixture(t).Status(ctx); st.State != StateOK || st.Error != "" {
		t.Errorf("fixture: %+v", st)
	}
}

func TestContactNames(t *testing.T) {
	c := &contacts{byNumber: map[string]string{}, bySeven: map[string]string{}, byEmail: map[string]string{"alice@example.com": "Alice"}}
	c.addNumber("+86 138 0000 0000", "示例甲")
	c.addNumber("(415) 555-0100", "Example B")
	c.addNumber("555 0101", "示例乙")
	c.addNumber("+1 555 0199", "示例丙")
	c.addNumber("+44 555 0199", "示例丁") // the same last seven digits as the contact above: neither by seven
	for handle, want := range map[string]string{
		"+8613800000000":    "示例甲",
		"+14155550100":      "Example B",
		"+15550101":         "示例乙",
		"ALICE@example.com": "Alice",
		"+15550199":         "示例丙", // its own ten digits
		"+15550198":         "",
		"12345":             "",
		"":                  "",
	} {
		if got := c.name(handle); got != want {
			t.Errorf("%q = %q, want %q", handle, got, want)
		}
	}
	for row, want := range map[contactRow]string{
		{First: p("三"), Last: p("张")}:           "张三",
		{First: p("Alice"), Last: p("Example")}: "Alice Example",
		{Nick: p("小王")}:                         "小王",
		{Org: p("示例公司")}:                        "示例公司",
		{First: p(" "), Org: p("示例公司")}:         "示例公司",
		{First: p("Bob")}:                       "Bob",
	} {
		if got := row.name(); got != want {
			t.Errorf("%+v = %q, want %q", row, got, want)
		}
	}
}

func p(s string) *string { return &s }

func TestAppleTime(t *testing.T) {
	ns := time.Date(2026, 10, 30, 8, 0, 0, 0, time.UTC)
	if got := appleTime((ns.Unix() - appleEpoch) * 1e9); !got.Equal(ns) {
		t.Errorf("nanoseconds: %s", got)
	}
	old := time.Date(2016, 5, 1, 0, 0, 0, 0, time.UTC)
	if got := appleTime(old.Unix() - appleEpoch); !got.Equal(old) {
		t.Errorf("seconds: %s", got)
	}
	if !appleTime(0).IsZero() {
		t.Error("zero")
	}
}

// TestSQLiteCancelHelper acts as a fake sqlite3 binary when invoked by TestContactsCancelDoesNotPoisonCache.
func TestSQLiteCancelHelper(t *testing.T) {
	realSQLite := os.Getenv("IMESSAGE_TEST_REAL_SQLITE")
	if realSQLite == "" {
		return
	}
	var args []string
	for i, a := range os.Args {
		if a == "--" {
			args = os.Args[i+1:]
			break
		}
	}
	match := os.Getenv("IMESSAGE_TEST_CANCEL_MATCH")
	cancelURL := os.Getenv("IMESSAGE_TEST_CANCEL_URL")
	if match != "" && cancelURL != "" && len(args) > 0 && strings.Contains(args[len(args)-1], match) {
		resp, err := http.Get(cancelURL)
		if err == nil {
			_ = resp.Body.Close()
		}
		os.Exit(1)
	}
	cmd := exec.Command(realSQLite, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

func makeCancelSQLiteWrapper(t *testing.T, realSQLite, match string, onMatch func()) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper requires POSIX sh")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(onMatch)
		select {
		case <-r.Context().Done():
		case <-done:
		}
	}))
	t.Cleanup(srv.Close)

	wrapper := filepath.Join(t.TempDir(), "sqlite3-wrap")
	script := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n  *%s*) IMESSAGE_TEST_REAL_SQLITE=%q IMESSAGE_TEST_CANCEL_MATCH=%q IMESSAGE_TEST_CANCEL_URL=%q exec %q -test.run=^TestSQLiteCancelHelper$ -- \"$@\" ;;\n  *) exec %q \"$@\" ;;\nesac\n",
		match, realSQLite, match, srv.URL, self, realSQLite)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return wrapper
}

func copyHomeWithInboundContact(t *testing.T, realSQLite string, withEmptyTopBook bool) string {
	t.Helper()
	home := t.TempDir()
	if err := os.CopyFS(home, os.DirFS("testdata/home")); err != nil {
		t.Fatal(err)
	}
	chatDB := filepath.Join(home, "Library", "Messages", "chat.db")
	if err := os.Chmod(chatDB, 0o600); err != nil {
		t.Fatal(err)
	}
	// Saved contact +15550101 (李四) writes to us in a one-to-one chat where we have never replied.
	// With working contacts KeepContacts retains this message; with an empty contacts cache it is dropped.
	sql := `INSERT INTO chat (ROWID, guid, style, chat_identifier, service_name, display_name)
  VALUES (950, 'iMessage;-;+15550101', 45, '+15550101', 'iMessage', '');
INSERT INTO message (ROWID, guid, text, handle_id, service, date, is_from_me, is_read, item_type, associated_message_type)
  VALUES (950, 'msg-950', 'Inbound from saved contact', 4, 'iMessage', 800000000000000000, 0, 0, 0, 0);
INSERT INTO chat_handle_join (chat_id, handle_id) VALUES (950, 4);
INSERT INTO chat_message_join (chat_id, message_id, message_date) VALUES (950, 950, 800000000000000000);`
	if out, err := exec.CommandContext(t.Context(), realSQLite, chatDB, sql).CombinedOutput(); err != nil {
		t.Fatalf("insert inbound contact chat: %v: %s", err, out)
	}
	if withEmptyTopBook {
		schema, err := os.ReadFile(filepath.Join("testdata", "gen", "addressbook-schema.sql"))
		if err != nil {
			t.Fatal(err)
		}
		topBook := filepath.Join(home, "Library", "Application Support", "AddressBook", "AddressBook-v22.abcddb")
		cmd := exec.CommandContext(t.Context(), realSQLite, topBook)
		cmd.Stdin = strings.NewReader(string(schema))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create top-level address book: %v: %s", err, out)
		}
	}
	return home
}

func TestContactsCancelDoesNotPoisonCache(t *testing.T) {
	realSQLite := sqlite3WithJSON(t)

	hasInboundContact := func(page ChangesPage) bool {
		for _, b := range page.Batches {
			if b.Chat.Name == "李四" {
				for _, m := range b.Messages {
					if m.ID == "950" {
						return true
					}
				}
			}
		}
		return false
	}

	t.Run("cold_cancel_does_not_cache_empty_contacts", func(t *testing.T) {
		home := copyHomeWithInboundContact(t, realSQLite, false)
		cctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &Reader{
			home:       home,
			sqlitePath: makeCancelSQLiteWrapper(t, realSQLite, "AddressBook-v22.abcddb", cancel),
			via:        "ssh",
		}
		if _, err := r.Changes(cctx, "949", 50, time.Time{}, KeepContacts); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled Changes = %v, want context.Canceled", err)
		}
		// Switch back to real sqlite3 and verify the cache was not poisoned with an empty map.
		r.sqlitePath = realSQLite
		page, err := r.Changes(context.Background(), "949", 50, time.Time{}, KeepContacts)
		if err != nil {
			t.Fatalf("healthy Changes after cancel: %v", err)
		}
		if !hasInboundContact(page) {
			t.Fatalf("inbound saved-contact message was dropped after earlier cancel: %+v", page)
		}
	})

	t.Run("mid_multibook_cancel_does_not_return_partial_or_poison_cache", func(t *testing.T) {
		home := copyHomeWithInboundContact(t, realSQLite, true)
		cctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r := &Reader{
			home:       home,
			sqlitePath: makeCancelSQLiteWrapper(t, realSQLite, filepath.Join("Sources", "S1", "AddressBook-v22.abcddb"), cancel),
			via:        "ssh",
		}
		if _, err := r.Changes(cctx, "949", 50, time.Time{}, KeepContacts); !errors.Is(err, context.Canceled) {
			t.Errorf("mid-multibook canceled Changes = %v, want context.Canceled", err)
		}
		r.sqlitePath = realSQLite
		page, err := r.Changes(context.Background(), "949", 50, time.Time{}, KeepContacts)
		if err != nil {
			t.Fatalf("healthy Changes after mid-multibook cancel: %v", err)
		}
		if !hasInboundContact(page) {
			t.Fatalf("inbound saved-contact message was dropped after mid-multibook cancel: %+v", page)
		}
	})

	t.Run("expired_cache_refresh_cancel_preserves_existing_contacts", func(t *testing.T) {
		home := copyHomeWithInboundContact(t, realSQLite, false)
		r := &Reader{home: home, sqlitePath: realSQLite, via: "ssh"}
		if _, err := r.Chats(context.Background(), 50, "", KeepContacts); err != nil {
			t.Fatalf("warm Chats: %v", err)
		}
		r.mu.Lock()
		r.loaded = time.Now().Add(-10 * time.Minute)
		r.mu.Unlock()

		cctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r.sqlitePath = makeCancelSQLiteWrapper(t, realSQLite, "AddressBook-v22.abcddb", cancel)
		if _, err := r.Chats(cctx, 50, "", KeepContacts); !errors.Is(err, context.Canceled) {
			t.Errorf("canceled refresh Chats = %v, want context.Canceled", err)
		}
		r.mu.Lock()
		cached := r.contacts
		r.mu.Unlock()
		if cached == nil || cached.name("+15550101") != "李四" {
			t.Fatalf("canceled refresh wiped cached contacts: %+v", cached)
		}
	})
}

func TestContactsAreaCodeAmbiguity(t *testing.T) {
	// 10-digit stored contact must NOT match a 10+-digit handle from another area code;
	// shared 10-digit numbers across two contacts must resolve to "" (ambiguous).
	c := &contacts{byNumber: map[string]string{}, bySeven: map[string]string{}, byEmail: map[string]string{}}
	c.addNumber("(415) 555-0100", "Example B")
	c.addNumber("555 0101", "Example Seven")
	if got := c.name("+12125550100"); got != "" {
		t.Fatalf("cross-area-code 10-digit handle matched %q, want empty", got)
	}
	if got := c.name("5550100"); got != "Example B" {
		t.Fatalf("7-digit handle = %q, want Example B", got)
	}
	if got := c.name("+12125550101"); got != "Example Seven" {
		t.Fatalf("area-code handle for 7-digit contact = %q, want Example Seven", got)
	}
	c.addNumber("(415) 555-0142", "Alice Example")
	c.addNumber("+1 415 555 0142", "Bob Example")
	if got := c.name("+14155550142"); got != "" {
		t.Fatalf("shared 10-digit number = %q, want empty (ambiguous)", got)
	}
}
