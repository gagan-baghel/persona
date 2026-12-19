package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// T4/T7: open encrypted account rows through the standard program. Reopen
// after renumbering just one rule folder, then retry an unpublished page.
func TestMailIMAPFolderCheckpointAcrossRestart(t *testing.T) {
	db := storagePostgres(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "secret.key")
	secrets := secretkey.New(key)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mem := imapmemserver.New()
	srv := imapserver.New(&imapserver.Options{InsecureAuth: true, NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
		return mem.NewSession(), nil, nil
	}})
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { srv.Close() })
	const folder = "Rules #v"
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	users := map[string]*imapmemserver.User{}
	appendMail := func(account, box, subject string, when time.Time) {
		raw := fmt.Sprintf("From: sender@example.com\r\nTo: %s@example.com\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@example.com>\r\n\r\nbody %s\r\n", account, subject, when.Format(time.RFC1123Z), subject, subject)
		if _, err := users[account].Append(box, strings.NewReader(raw), &imap.AppendOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	var rows []mailwire.AccountRow
	for _, id := range []string{"one", "two"} {
		email := id + "@example.com"
		password := "fixture-" + id
		u := imapmemserver.NewUser(email, password)
		users[id] = u
		mem.AddUser(u)
		for _, box := range []string{"INBOX", folder} {
			if err := u.Create(box, nil); err != nil {
				t.Fatal(err)
			}
			appendMail(id, box, "old", at)
		}
		data, err := json.Marshal(mailwire.MailAccount{ID: mailwire.MailAccountID(id), Email: email, Username: email, Provider: mailwire.ProviderIMAP, Auth: mailwire.AuthPassword, IMAPHost: "127.0.0.1", IMAPPort: listener.Addr().(*net.TCPAddr).Port, IMAPSecurity: "none"})
		if err != nil {
			t.Fatal(err)
		}
		sealed, err := secrets.Seal(password)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, mailwire.AccountRow{ID: id, Email: email, Data: data, PasswordEnc: sealed})
	}
	if err := db.ReplaceMailAccounts(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.ReplaceMailAccounts(context.Background(), nil); err != nil {
			t.Error(err)
		}
	})
	open := func() mailFixture {
		service := openTestMail(t, dir, db)
		return mailFixture{h: &Manager{mail: service}}
	}
	c := open()
	initial, cursor := receiptChanges(t, c, `{"one":1,"two":1}`, 2)
	engine := &kb.Engine{Store: openMailStore(t, t.TempDir())}
	for _, batch := range initial {
		ingestMail(t, engine, batch, 1)
	}
	cur := cursorOf(t, cursor)
	rule := assistantwire.MailFolderKey("one", folder)
	other := assistantwire.MailFolderKey("two", folder)
	for _, key := range []string{"one", "two", rule, other} {
		if cur[key] != 1 || cur[key+"#v"] == 0 {
			t.Fatalf("missing checkpoint %s in %s", key, cursor)
		}
	}
	if err := c.h.mail.(io.Closer).Close(); err != nil {
		t.Fatal(err)
	}
	if err := users["one"].Delete(folder); err != nil {
		t.Fatal(err)
	}
	if err := users["one"].Create(folder, nil); err != nil {
		t.Fatal(err)
	}
	appendMail("one", folder, "old", at)
	appendMail("one", folder, "new-rule", at.Add(time.Minute))
	appendMail("two", "INBOX", "new-inbox", at.Add(time.Minute))
	c = open()
	page, next := receiptChanges(t, c, cursor, 2)
	for _, batch := range page {
		msg := batch.Messages[0]
		switch batch.Chat.ID {
		case "one-sender@example.com":
			if !strings.HasPrefix(msg.ID, rule+":v") || !strings.Contains(msg.Text, "body new-rule") {
				t.Fatalf("wrong rule message %+v", msg)
			}
		case "two-sender@example.com":
			if msg.ID != "2" || !strings.Contains(msg.Text, "body new-inbox") {
				t.Fatalf("wrong inbox message %+v", msg)
			}
		default:
			t.Fatalf("unexpected chat %s", batch.Chat.ID)
		}
		ingestMail(t, engine, batch, 1)
	}
	saved := cursorOf(t, next)
	if saved[rule+"#e"] != 1 || saved[rule+"#v"] == cur[rule+"#v"] || saved[other+"#e"] != 0 || saved[other] != 1 || saved["one"] != 1 || saved["two"] != 2 {
		t.Fatalf("generation escaped folder: %s", next)
	}
	replay, retry := receiptChanges(t, c, cursor, 2)
	if retry != next {
		t.Fatalf("unstable checkpoint %s / %s", next, retry)
	}
	for _, batch := range replay {
		ingestMail(t, engine, batch, 0)
	}
	receiptChanges(t, c, next, 0)
	saved[rule+"#h"] = 999
	broken, _ := json.Marshal(saved)
	_, repaired := receiptChanges(t, c, string(broken), 0)
	if repaired != next {
		t.Fatalf("invalid gap not repaired: %s", repaired)
	}
}
