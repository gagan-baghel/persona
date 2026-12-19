package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/server/internal/extmgr/mailhost"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// The fixture uses pre-migration database and secret.key formats directly.
// Opening and closing the program may not rewrite a single ciphertext.
func TestMailAccountsAcrossKeyRotationAndRestart(t *testing.T) {
	ctx := t.Context()
	db := storagePostgres(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "secret.key")
	old := secretkey.New(key)
	seal := func(plain string) string {
		v, err := old.Seal(plain)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	const oauth = `{"provider":"microsoft","client_id":"fixture","refresh_token":"old-outlook-grant"}`
	rows := []mailwire.AccountRow{
		{ID: "one", Email: "one@example.com", Data: json.RawMessage(`{"id":"one","email":"one@example.com","username":"one","provider":"imap","auth":"password"}`), PasswordEnc: seal("old-password")},
		{ID: "two", Email: "two@example.com", Data: json.RawMessage(`{"id":"two","email":"two@example.com","username":"two","provider":"outlook","auth":"oauth2","status":"ok"}`), OAuthEnc: seal(oauth)},
	}
	if err := db.ReplaceMailAccounts(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if err := db.PutSetting(ctx, mailwire.MicrosoftClientSetting, map[string]string{"enc": seal("fixture-client")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.ReplaceMailAccounts(context.Background(), nil); err != nil {
			t.Error(err)
		}
		if err := db.PutSetting(context.Background(), mailwire.MicrosoftClientSetting, map[string]string{}); err != nil {
			t.Error(err)
		}
	})
	read := func() map[string]mailwire.AccountRow {
		got, err := db.MailAccounts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := make(map[string]mailwire.AccountRow)
		for _, r := range got {
			out[r.ID] = r
		}
		return out
	}
	before := read()
	prev, err := secretkey.ReadKey(key)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := secretkey.Fresh()
	if err != nil {
		t.Fatal(err)
	}
	if err := secretkey.WriteKeys(secretkey.PrevPath(key), prev); err != nil {
		t.Fatal(err)
	}
	if err := secretkey.WriteKeys(key, fresh); err != nil {
		t.Fatal(err)
	}
	if _, err := secretkey.New(key).Open(rows[0].PasswordEnc); err == nil {
		t.Fatal("fixture did not require a fallback key")
	}
	open := func() programFixture {
		return openTestMail(t, dir, db)
	}
	s := open()
	accounts, err := s.ListAccounts()
	if err != nil || len(accounts) != 2 {
		t.Fatalf("load accounts: %v", err)
	}
	for _, a := range accounts {
		if a.Status != "ok" || a.Password != "" || a.OAuth != nil {
			t.Fatal("public account includes credentials or lost its default status")
		}
	}
	for _, tc := range []struct{ id, want, absent string }{{"one", "old-password", "old-outlook-grant"}, {"two", "old-outlook-grant", "old-password"}} {
		data, err := s.ExportAccount(tc.id)
		if err != nil || !strings.Contains(string(data), tc.want) || strings.Contains(string(data), tc.absent) {
			t.Fatal("legacy grant did not round trip under its own account")
		}
	}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/mail/oauth/microsoft/config", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"client_id":"fixture-client"`) {
		t.Fatal("Microsoft setting did not open with fallback key")
	}
	s.Close()
	if _, err := s.ExportAccount("one"); err == nil {
		t.Fatal("closed service still exposed credentials")
	}
	if !reflect.DeepEqual(before, read()) {
		t.Fatal("original rows rewritten")
	}
	restored := open()
	if err := restored.DeleteAccount("one"); err != nil {
		t.Fatal(err)
	}
	after := read()
	if len(after) != 1 || after["two"].PasswordEnc != "" {
		t.Fatal("delete did not isolate the surviving account")
	}
	if got, err := secretkey.New(key).Open(after["two"].OAuthEnc); err != nil || got != oauth {
		t.Fatal("normal write did not use the current key and historical OAuth JSON")
	}
	restored.Close()
	again := open()
	if list, err := again.ListAccounts(); err != nil || len(list) != 1 || list[0].ID != "two" {
		t.Fatal("deleted login revived after restart")
	}
	if err := again.DeleteAccount("two"); err != nil {
		t.Fatal(err)
	}
	again.Close()
	if list, err := open().ListAccounts(); err != nil || len(list) != 0 {
		t.Fatal("deleted OAuth grant revived after restart")
	}
}

// Only the receiving manager's key may open the rows after a transfer.
func TestMailTransferResealsInPostgres(t *testing.T) {
	ctx := t.Context()
	db := storagePostgres(t)
	t.Cleanup(func() {
		if err := db.ReplaceMailAccounts(context.Background(), nil); err != nil {
			t.Error(err)
		}
	})
	src, dst := t.TempDir(), t.TempDir()
	from := openTestMail(t, src, &mailRows{})
	to := openTestMail(t, dst, db)
	fixtures := map[string]string{
		"p": `{"id":"p","email":"p@example.com","auth":"password","password":"fixture-password"}`,
		"o": `{"id":"o","email":"o@example.com","auth":"oauth2","provider":"gmail","oauth":{"client_id":"fixture","refresh_token":"fixture-refresh"}}`,
	}
	for id, seed := range fixtures {
		if _, err := from.ImportAccount([]byte(seed)); err != nil {
			t.Fatal(err)
		}
		transfer, err := from.ExportAccount(id)
		if err != nil {
			t.Fatal(err)
		}
		a, err := to.ImportAccount(transfer)
		if err != nil || a.ID.String() != id || a.Password != "" || a.OAuth != nil {
			t.Fatal("transfer lost identity or exposed credentials")
		}
	}
	to.Close()
	rows, err := db.MailAccounts(ctx)
	if err != nil || len(rows) != len(fixtures) {
		t.Fatalf("read %d rows, %v", len(rows), err)
	}
	oldKey := secretkey.New(filepath.Join(src, "secret.key"))
	reopened := openTestMail(t, dst, db)
	for _, row := range rows {
		sealed, want := row.PasswordEnc, "fixture-password"
		if row.ID == "o" {
			sealed, want = row.OAuthEnc, "fixture-refresh"
		}
		if sealed == "" || strings.Contains(string(row.Data), "fixture-") || strings.Contains(sealed, want) {
			t.Fatal("missing sealed column or plaintext in storage")
		}
		if _, err := oldKey.Open(sealed); err == nil {
			t.Fatal("sender key opened recipient ciphertext")
		}
		transfer, err := reopened.ExportAccount(row.ID)
		if err != nil || !strings.Contains(string(transfer), want) {
			t.Fatal("recipient could not recover its credential after restart")
		}
	}
}

// The manager key belongs to the host, even when its directory does not exist yet.
func TestMailStoreKeyInANewDirectory(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "managers", "assistant", "secret.key")
	load := func() error {
		_, err := mailhost.StoreCall(t.Context(), dir, &mailRows{}, secretkey.NewWithFallback(path), sdk.RuntimeConfig{}, "mailstore.load", nil)
		return err
	}
	if err := load(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 || info.Size() != 32 {
		t.Fatalf("key mode %o, size %d", info.Mode().Perm(), info.Size())
	}
	if err := os.WriteFile(path, []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := load(); err == nil {
		t.Fatal("loaded Mail with a five-byte key")
	}
}

func TestMailLegacyFileImport(t *testing.T) {
	ctx, dir := t.Context(), t.TempDir()
	db := storagePostgres(t)
	t.Cleanup(func() {
		if err := db.ReplaceMailAccounts(context.Background(), nil); err != nil {
			t.Error(err)
		}
	})
	key := secretkey.NewWithFallback(filepath.Join(dir, "secret.key"))
	sealed, err := key.Seal("fixture-password")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "mail_accounts.json")
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	load := func() (any, error) {
		return mailhost.StoreCall(ctx, dir, db, key, sdk.RuntimeConfig{}, "mailstore.load", nil)
	}
	write("{")
	if _, err := load(); err == nil {
		t.Fatal("accepted invalid legacy file")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("lost the original file after an import failure")
	}
	write(`{"accounts":[{"id":"one","email":"one@example.com","auth":"password","error":"private diagnostic","password_enc":"` + sealed + `"}]}`)
	for _, stage := range []string{"first load", "restart", "interrupted rename"} {
		if stage == "interrupted rename" {
			write(`{"accounts":[{"id":"other"}]}`)
		}
		result, err := load()
		if err != nil {
			t.Fatal(err)
		}
		snapshot := result.(sdk.AccountSnapshot)
		if len(snapshot.Rows) != 1 || snapshot.Rows[0].ID != "one" {
			t.Fatalf("%s: lost original account", stage)
		}
		if value, err := secretkey.OpenWith(snapshot.Config.Key, snapshot.Rows[0].PasswordEnc); err != nil || value != "fixture-password" {
			t.Fatalf("%s: worker cannot open the credential", stage)
		}
		rows, err := db.MailAccounts(ctx)
		if err != nil || len(rows) != 1 || rows[0].PasswordEnc != sealed || strings.Contains(string(rows[0].Data), sealed) || strings.Contains(string(rows[0].Data), "private diagnostic") {
			t.Fatalf("%s: changed stored secret", stage)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: legacy file remains", stage)
		}
		if _, err := os.Stat(path + ".migrated"); err != nil {
			t.Fatal(err)
		}
	}
}
