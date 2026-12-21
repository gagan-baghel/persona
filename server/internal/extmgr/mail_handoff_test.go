//go:build !persona_without_mail && !persona_core_only

package extmgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/mailwire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

func mailMarketManifest() []byte {
	return bytes.Replace(portable.Manifest, []byte("1.0.0"), []byte("2.0.0"), 1)
}

// The real registered program runs in the test subprocess, once per generation.
func init() {
	if len(os.Args) == 3 && os.Args[1] == "mail" && os.Args[2] == "2.0.0" {
		portable.Manifest = mailMarketManifest()
	}
}

// Stall one IMAP LIST or SELECT on the socket until the retiring process closes it. A
// second login before EOF would mean both generations could poll the account.
type mailPoll struct {
	armed            atomic.Bool
	entered, drained chan struct{}
	overlap          atomic.Bool
}
type pollSession struct {
	imapserver.SessionMove
	poll   *mailPoll
	socket net.Conn
}

func (m *mailPoll) session(c *imapserver.Conn, s imapserver.Session) imapserver.Session {
	return &pollSession{s.(imapserver.SessionMove), m, c.NetConn()}
}

func (s *pollSession) Login(user, password string) error {
	select {
	case <-s.poll.entered:
		select {
		case <-s.poll.drained:
		default:
			s.poll.overlap.Store(true)
		}
	default:
	}
	return s.SessionMove.Login(user, password)
}

func (s *pollSession) stallIfArmed() error {
	if !s.poll.armed.CompareAndSwap(true, false) {
		return nil
	}
	close(s.poll.entered)
	_ = s.socket.SetReadDeadline(time.Now().Add(10 * time.Second))
	if _, err := s.socket.Read(make([]byte, 1)); errors.Is(err, io.EOF) {
		close(s.poll.drained)
	}
	return io.EOF
}

func (s *pollSession) List(w *imapserver.ListWriter, ref string, patterns []string, opts *imap.ListOptions) error {
	if err := s.stallIfArmed(); err != nil {
		return err
	}
	return s.SessionMove.List(w, ref, patterns, opts)
}

func (s *pollSession) Select(mailbox string, options *imap.SelectOptions) (*imap.SelectData, error) {
	if err := s.stallIfArmed(); err != nil {
		return nil, err
	}
	return s.SessionMove.Select(mailbox, options)
}

func startHostedMail(m *Manager) {
	m.startMail()
	m.connectors = m.newConnectors(nil)
	m.extensions = newExtensionsWith(m.cfg.dir, nil, m.logf, m)
	m.extensions.sandboxes.noDefault = true
	m.startTokenRecord(m.ctx)
	m.startConnectors(m.ctx)
}

func stopHostedMail(m *Manager) {
	m.extensions.ops.wg.Wait()
	m.connectors.Stop()
	if hp := m.extensions.get(mailID); hp != nil {
		hp.stop()
	}
}

func TestMailStandardHandoffPostgres(t *testing.T) {
	ctx, id := t.Context(), mailID
	store := isolatedExtensionStore(t)
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	h.ctx, h.store, h.opts.Store = ctx, store, store
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	port, attempts, messages := receiptSMTP(t, true)
	poll := &mailPoll{entered: make(chan struct{}), drained: make(chan struct{})}
	fixture, user, validity := outboundMailboxWithSession(t, port, poll.session)
	const folder = "Rules #v"
	must(user.Create(folder, nil))
	raw := fmt.Sprintf("From: sender@example.com\r\nSubject: Invoice\r\nDate: %s\r\nMessage-ID: <item@example.com>\r\n\r\nhello", time.Now().UTC().Format(time.RFC1123Z))
	_, err := user.Append(folder, strings.NewReader(raw), &imap.AppendOptions{})
	must(err)

	accounts, err := fixture.ListAccounts()
	must(err)
	data, err := json.Marshal(accounts[0])
	must(err)
	pw, err := h.secret.Seal("secret")
	must(err)
	must(store.ReplaceMailAccounts(ctx, []mailwire.AccountRow{{ID: "acc1", Email: "me@example.com", Data: data, PasswordEnc: pw}}))
	must(store.PutSetting(ctx, connectorSettingsKey, connectorSettings{Archive: map[string]bool{id: true}, Inbox: map[string]bool{id: false}}))
	clock := &stepClock{t: time.Now()}
	start := func(m *Manager) {
		startHostedMail(m)
		opts := m.subscriptionOptions(subscriptions.NewDBStore(store))
		opts.Clock = clock
		m.subs = subscriptions.New(opts)
	}
	start(h)
	t.Cleanup(func() { stopHostedMail(h) })
	reg := h.extensions.reg
	builtin := reg.SnapshotExact(id)
	if builtin == nil || !reg.CanHandoffBuiltin(id) || !builtin.Record.Enabled || builtin.Problem != "" {
		t.Fatal("missing enabled builtin")
	}
	var subID, attachment string
	cursor := `{"acc1":3,"previous":19,"previous#v":7}`
	check := func(source, version string) {
		t.Helper()
		p := reg.SnapshotExact(id)
		if p == nil || p.Record.Source != source || p.Record.Version != version || p.Record.StorageKey() != id || p.Record.InstalledAt.UnixMicro() != builtin.Record.InstalledAt.UnixMicro() {
			t.Fatal("changed installation")
		}
		if !h.trustedMail(ctx, p) {
			t.Fatal("Mail provider not admitted")
		}
		waitLong(t, "Mail ready", func() bool { return h.connectors.Offers(mailwire.ToolSearch) && h.connectors.Offers(mailwire.ToolSend) })
		list, err := h.mail.ListAccounts()
		must(err)
		if len(list) != 1 || list[0].ID != "acc1" {
			t.Fatal("missing account")
		}
		msg, err := h.mail.GetMessage(ctx, "acc1", 1, "INBOX")
		must(err)
		if msg.Subject != "Notes" || len(msg.Attachments) != 1 {
			t.Fatal("unexpected message")
		}
		if attachment == "" {
			attachment = msg.Attachments[0].ID.String()
		}
		_, file, err := h.mail.FetchAttachment(ctx, "acc1", 1, "INBOX", attachment, 1024)
		must(err)
		if string(file) != "abc" {
			t.Fatal("lost historical attachment")
		}
		if code, out := call(t, h.routes(), "GET", "/api/v1/mail/accounts", h.cfg.Token, ""); code != 200 || !strings.Contains(fmt.Sprint(out), "acc1") || strings.Contains(fmt.Sprint(out), "secret") {
			t.Fatalf("old route %d", code)
		}
		rows, err := store.MailAccounts(ctx)
		must(err)
		if len(rows) != 1 || rows[0].PasswordEnc != pw {
			t.Fatal("changed sealed credential")
		}
		if h.connectors.Feeds(id, connector.FeedInbox) {
			t.Fatal("lost Inbox switch")
		}
		if got, _ := h.readMail(ctx); got != nil {
			t.Fatal("disabled Inbox read")
		}
		archive, err := h.kbArchive(ctx, id)
		must(err)
		batches, next, more, err := archive.Changes(ctx, cursor, 20)
		must(err)
		want := 0
		if subID == "" {
			want = 1
		}
		var keys map[string]uint32
		must(json.Unmarshal([]byte(next), &keys))
		if more || len(batches) != want || keys["acc1"] != 3 || keys["previous"] != 19 || keys["previous#v"] != 7 || keys[portable.FolderKey("acc1", folder)] != 1 {
			t.Fatalf("archive: %d batches, next %s", len(batches), next)
		}
		cursor = next
		if subID == "" {
			recipe := subscriptions.Recipe{Mode: "items", Tool: "search", Args: json.RawMessage(`{"account_id":"acc1","mailbox":"Rules #v","query":"invoice"}`), ItemsPath: "$.messages", Fields: &connector.SubscriptionFields{ID: "$.id", Title: "$.title", Sender: "$.sender", Time: "$.time", Body: "$.body"}, Kind: "sub_mail", GroupBy: "source"}
			sub, err := h.subs.Create(ctx, subscriptions.CreateRequest{Connector: id, Source: id, Recipe: &recipe}, subscriptions.Actor{})
			must(err)
			subID = sub.ID
			on := true
			_, err = h.subs.Update(ctx, subID, subscriptions.Patch{Revision: sub.Revision, ToInbox: &on}, subscriptions.Actor{})
			must(err)
		}
		clock.advance(time.Hour)
		h.subs.RunDue(ctx)
		_, runs, err := h.subs.Get(ctx, subID)
		must(err)
		if len(runs) == 0 || runs[0].New != want || runs[0].Count != 1 || runs[0].Error != nil {
			t.Fatalf("subscription: %+v", runs)
		}

	}
	check(extension.SourceBuiltin, "1.0.0")
	dir := t.TempDir()
	must(os.WriteFile(filepath.Join(dir, extension.ManifestFile), mailMarketManifest(), 0644))
	must(os.Mkdir(filepath.Join(dir, "bin"), 0755))
	for _, target := range []string{"linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64"} {
		must(os.WriteFile(filepath.Join(dir, "bin", "mail-"+target), []byte(fmt.Sprintf("#!/bin/sh\nexec %q mail 2.0.0\n", selfExecutable())), 0755))
	}
	if _, err := reg.Preview(ctx, "dir:"+dir, id); err == nil {
		t.Fatal("unsigned handoff")
	}
	mid := stageOfficialVoice(t, h, deviceToken("dev_phone", roleFull), dir)
	rec, entry, err := h.marketEntry(mid, id)
	must(err)
	bad := rec
	bad.Signature.KeyID = "other"
	if h.builtinMarketUpgrade(bad, entry) {
		t.Fatal("invalid signer")
	}
	bad = rec
	bad.Spec = "github:example/unofficial"
	if h.builtinMarketUpgrade(bad, entry) {
		t.Fatal("unofficial source")
	}
	extra := *entry
	extra.Parsed, err = extension.Parse(mailMarketManifest())
	must(err)
	extra.Parsed.Permissions.HubAPI = true
	if h.builtinMarketUpgrade(rec, &extra) {
		t.Fatal("expanded permissions")
	}
	market, err := h.market(rec)
	must(err)
	upgrade := func() {
		t.Helper()
		if !h.builtinMarketUpgrade(rec, entry) {
			t.Fatal("no official upgrade")
		}
		preview, err := reg.PreviewMarket(ctx, market, mid, entry, id)
		must(err)
		row, err := reg.UpgradePlan(ctx, id, preview.ID, preview.Digest, nil, "test")
		must(err)
		if !row.Record.VerifiedBuiltinPredecessor() {
			t.Fatal("missing verified predecessor")
		}
	}
	retired := func(hp *hubExtension) {
		t.Helper()
		if hp.proc.Generation() != 0 {
			t.Fatal("old worker still running")
		}
		if _, err := h.mailClient(hp).ListAccounts(); err == nil {
			t.Fatal("old worker accessed accounts")
		}
	}
	first := h.extensions.get(id)
	archive, err := h.kbArchive(ctx, id)
	must(err)
	poll.armed.Store(true)
	done := make(chan bool, 1)
	go func(checkpoint string) {
		_, next, _, err := archive.Changes(ctx, checkpoint, 20)
		done <- err != nil && next == checkpoint
	}(cursor)
	select {
	case <-poll.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("no in-flight IMAP LIST/SELECT")
	}
	upgrade()
	retired(first)
	select {
	case <-poll.drained:
	case <-time.After(5 * time.Second):
		t.Fatal("stale IMAP socket")
	}
	if !<-done {
		t.Fatal("canceled archive published state")
	}
	check(extension.SourceInstalled, "2.0.0")
	if poll.overlap.Load() {
		t.Fatal("overlapping IMAP generations")
	}
	installed := reg.SnapshotExact(id)
	for _, alter := range []func(*extension.Record){
		func(r *extension.Record) { r.MarketKey = "other" },
		func(r *extension.Record) { r.Origin = "dir:mail" },
		func(r *extension.Record) { r.Granted.Network = nil },
	} {
		copy := *installed
		alter(&copy.Record)
		if h.trustedMail(ctx, &copy) {
			t.Fatal("untrusted provider")
		}
	}
	card, op := prepareMailCard(t, h, mailwire.ToolSend, receiptSend)
	yes := true
	answer := proto.Resolution{Allow: &yes}
	_, err = op.Apply(ctx, answer)
	must(err)
	if _, err = op.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) || attempts.Load() != 1 {
		t.Fatalf("repeated send: %v %d", err, attempts.Load())
	}
	sent := <-messages
	second := h.extensions.get(id)
	stopHostedMail(h)
	fresh := newTestManagerWithModules(t, moduleswitch.Off(id))
	fresh.ctx, fresh.cfg.dir, fresh.secret, fresh.store, fresh.opts.Store = ctx, h.cfg.dir, h.secret, store, store
	h = fresh
	start(h)
	reg = h.extensions.reg
	disabled := func() {
		t.Helper()
		if h.connectors.Get(id) != nil {
			t.Fatal("dormant installation started")
		}
		if _, err := h.mail.ListAccounts(); err == nil {
			t.Fatal("disabled account access")
		}
	}
	disabled()
	retired(second)
	h.SyncModules(moduleswitch.Set{})
	check(extension.SourceInstalled, "2.0.0")
	prev := h.extensions.get(id)
	_, err = reg.Rollback(ctx, id, "test")
	must(err)
	retired(prev)
	check(extension.SourceBuiltin, "1.0.0")
	ledger, err := store.SentAsUsersForInteractions(ctx, []string{card.ID}, card.CreatedAt.Add(-time.Second))
	must(err)
	if len(ledger) != 1 || ledger[0].MessageRef == "" || !strings.Contains(sent, "<"+ledger[0].MessageRef+">") || attempts.Load() != 1 {
		t.Fatal("lost send receipt or duplicate delivery")
	}
	upgrade()
	check(extension.SourceInstalled, "2.0.0")
	prev = h.extensions.get(id)
	must(reg.SetEnabled(ctx, id, false, "test"))
	disabled()
	retired(prev)
	must(reg.SetEnabled(ctx, id, true, "test"))
	check(extension.SourceInstalled, "2.0.0")
	prev = h.extensions.get(id)
	must(reg.Uninstall(ctx, id, true, "test"))
	disabled()
	retired(prev)
	must(reg.SetEnabled(ctx, id, true, "test"))
	builtin = reg.SnapshotExact(id)
	check(extension.SourceBuiltin, "1.0.0")
	must(h.setConnectorFeed(ctx, id, connector.FeedInbox, true))
	inbox, code := h.readMail(ctx)
	if code != "" || inbox == nil || len(inbox.Accounts) != 1 || len(inbox.Accounts[0].Messages) != 3 {
		t.Fatalf("Inbox: %+v, %s", inbox, code)
	}
	for i, target := range []string{`"uid":1`, `"uids":[2,2,3]`} {
		args := fmt.Sprintf(`{"account_id":"acc1","mailbox":"INBOX",%s,"uid_validity":%d,"to_mailbox":"Archive"}`, target, validity)
		_, op := prepareMailCard(t, h, mailwire.ToolMove, args)
		_, err = op.Apply(ctx, answer)
		must(err)
		if _, err = op.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) {
			t.Fatalf("repeated move: %v", err)
		}
		status, err := user.Status("Archive", &imap.StatusOptions{NumMessages: true})
		must(err)
		if *status.NumMessages != uint32(1+2*i) {
			t.Fatal("move count")
		}
	}
}

func TestMailStandardCredentialsAndUnknownSendPostgres(t *testing.T) {
	ctx := t.Context()
	db := isolatedExtensionStore(t)
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	h.ctx, h.store, h.opts.Store = ctx, db, db
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	port, attempts, messages := receiptSMTP(t, false)
	fixture, _, _ := outboundMailbox(t, port)
	account, err := fixture.ExportAccount("acc1")
	must(err)
	const grant = `{"provider":"microsoft","client_id":"fixture","refresh_token":"fixture-refresh"}`
	enc, err := h.secret.Seal(grant)
	must(err)
	client, err := h.secret.Seal("fixture-client")
	must(err)
	must(db.PutSetting(ctx, mailwire.MicrosoftClientSetting, map[string]string{"enc": client}))
	must(db.ReplaceMailAccounts(ctx, []mailwire.AccountRow{{ID: "two", Email: "two@example.com", Data: json.RawMessage(`{"id":"two","email":"two@example.com","auth":"oauth2","provider":"outlook"}`), OAuthEnc: enc}}))
	startHostedMail(h)
	t.Cleanup(func() { stopHostedMail(h) })
	ready := func() { waitLong(t, "Mail ready", func() bool { return h.connectors.Offers(mailwire.ToolSend) }) }
	ready()
	code, config := call(t, h.routes(), "GET", "/api/v1/mail/oauth/microsoft/config", h.cfg.Token, "")
	if code != 200 || config["client_id"] != "fixture-client" {
		t.Fatal("missing Microsoft setting")
	}
	rows, err := db.MailAccounts(ctx)
	must(err)
	if len(rows) != 1 || rows[0].OAuthEnc != enc {
		t.Fatal("grant changed on load")
	}
	_, err = h.mail.ImportAccount(account)
	must(err)
	reg := h.extensions.reg
	must(reg.SetEnabled(ctx, mailID, false, "test"))
	must(reg.SetEnabled(ctx, mailID, true, "test"))
	ready()
	for _, test := range []struct{ id, want, absent string }{{"two", "fixture-refresh", "secret"}, {"acc1", "secret", "fixture-refresh"}} {
		data, err := h.mail.ExportAccount(test.id)
		must(err)
		if !bytes.Contains(data, []byte(test.want)) || bytes.Contains(data, []byte(test.absent)) {
			t.Fatal("account isolation lost")
		}
	}
	rows, err = db.MailAccounts(ctx)
	must(err)
	if len(rows) != 2 {
		t.Fatal("missing account")
	}
	for _, r := range rows {
		if bytes.Contains(r.Data, []byte("secret")) || bytes.Contains(r.Data, []byte("fixture-refresh")) {
			t.Fatal("plaintext stored")
		}
		if r.ID == "two" {
			plain, err := h.secret.Open(r.OAuthEnc)
			must(err)
			if plain != grant || r.PasswordEnc != "" {
				t.Fatal("grant changed")
			}
		}
	}
	must(h.mail.DeleteAccount("two"))
	if _, err = h.mail.ExportAccount("two"); !errors.Is(err, mailwire.ErrNoAccount) {
		t.Fatal("deleted grant readable")
	}
	_, op := prepareMailCard(t, h, mailwire.ToolSend, receiptSend)
	yes := true
	answer := proto.Resolution{Allow: &yes}
	_, err = op.Apply(ctx, answer)
	if err == nil || !strings.Contains(err.Error(), "maybe_sent") {
		t.Fatalf("uncertain send: %v", err)
	}
	raw := <-messages
	msg, parseErr := mail.ReadMessage(strings.NewReader(raw))
	must(parseErr)
	ref := strings.Trim(msg.Header.Get("Message-ID"), "<>")
	if ref == "" || !strings.Contains(err.Error(), ref) {
		t.Fatal("unknown result lost its Message-ID")
	}
	must(reg.SetEnabled(ctx, mailID, false, "test"))
	must(reg.SetEnabled(ctx, mailID, true, "test"))
	ready()
	if _, err = op.Apply(ctx, answer); !errors.Is(err, approval.ErrNotApplied) || attempts.Load() != 1 {
		t.Fatalf("replayed unknown send: %v", err)
	}
}
