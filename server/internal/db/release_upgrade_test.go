package db

import (
	"bufio"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nwverse/persona/server/internal/secretkey"
)

// releaseMigrationFiles are testdata's lists of a release's migrations, one file per release, each written by
//
//	git ls-tree --name-only <tag> server/internal/db/migrations/hub/ server/internal/db/migrations/manager/ \
//	    > server/internal/db/testdata/release-<tag>-migrations.txt
//
// After a release, add its list and remove the one before (docs/server/server.md, "Migrations").
const releaseMigrationFiles = "testdata/release-*-migrations.txt"

// releaseMigrations are the migrations a release had, from its list: today's embedded files of the same part and name
// (a migration that ran is never edited: scripts/ci/migration_freeze.py).
func releaseMigrations(t *testing.T, list string) fstest.MapFS {
	t.Helper()
	f, err := os.Open(list)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := fstest.MapFS{}
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		path, ok := strings.CutPrefix(strings.TrimSpace(lines.Text()), "server/internal/db/")
		if !ok || !strings.HasPrefix(path, "migrations/") {
			t.Fatalf("%s: %q is not a migration's path", list, lines.Text())
		}
		b, err := fs.ReadFile(migrations, path)
		if err != nil {
			t.Fatalf("%s lists %s, which this build does not have (renamed? db.go renumbered): %v", list, path, err)
		}
		out[path] = &fstest.MapFile{Data: b}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	if len(out) == 0 {
		t.Fatalf("%s lists no migrations", list)
	}
	return out
}

// releaseKey is the manager's secret.key in the release's database, and the sealed values were sealed with it
// (secretkey.SealWith, with fixed nonces): what the release's manager left in mail_accounts and connector_secrets.
const (
	releaseKey         = "previous-release-secret-key-0001"
	releaseMailSealed  = "bWFpbC1ub25jZS0xKeNEdaTtGxnkx/DJzclqYtQRchX2CLwf/IB7gZ3omX3V"
	releaseMailSecret  = "imap-app-password"
	releaseTokenSealed = "Y29ubi1ub25jZS0xfWvQ3XshCfZFGBAgl4OylBZPwbYsL+9dUHSgZc4R3W68WK83FjhvsqIT6A=="
	releaseTokenSecret = `{"token":"connector-token"}`
)

// The JSON values in the release's rows, as its hub and manager wrote them.
const (
	releasePrefs      = `{"input":true,"done":"long","live_activity":true,"lock_details":false,"mute_while_desktop":false}`
	releasePlan       = `[{"todo_id":"todo-book","title":"Book the train"},{"todo_id":"todo-pack","title":"Pack"}]`
	releaseTodoSource = `{"channel":"lark","chat_id":"chat-1","message_id":"message-1"}`
	// A draft reply sent from Persona: the Inbox recorded the send at the card's sent_at.
	releaseSentCard = `{"todo_id":"todo-reply","source":"lark","chat":"Trip planning","sender":"Alice Example",` +
		`"text":"Shall we take the 9:00 train?","draft":"Yes, booking it now","sent_at":"2026-11-18T09:02:00Z",` +
		`"sent":"Yes, booking it now"}`
	releaseReceipt  = `{"title":"Answer Alice about the train","state":"done"}`
	releaseLarkItem = `{"id":"inbox-lark-1","source":"lark","kind":"chat","account":"feishu","account_name":"Lark",` +
		`"title":"Trip planning","sender":"Alice Example","preview":"Shall we take the 9:00 train?","count":1,` +
		`"started_at":"2026-11-18T08:50:00Z","updated_at":"2026-11-18T09:02:00Z","status":"action",` +
		`"done_at":"2026-11-18T09:02:00Z","done_by":"replied","chain":[` +
		`{"id":"chain-1","at":"2026-11-18T08:50:00Z","kind":"received","text":"Shall we take the 9:00 train?","count":1},` +
		`{"id":"chain-2","at":"2026-11-18T09:02:00Z","kind":"sent","text":"Yes, booking it now","via":"user"}]}`
	releaseMailItem = `{"id":"inbox-mail-1","source":"mail","kind":"mail","account":"mail-1","account_name":"me@example.com",` +
		`"title":"Your hotel booking","sender":"Hotel Example","preview":"Your booking is confirmed","count":1,` +
		`"started_at":"2026-11-18T08:00:00Z","updated_at":"2026-11-18T08:00:00Z","status":"fyi","chain":[` +
		`{"id":"chain-3","at":"2026-11-18T08:00:00Z","kind":"received","text":"Your booking is confirmed","count":1}]}`
	releaseMailAccount = `{"id":"mail-1","name":"Me","email":"me@example.com","provider":"imap","auth":"password",` +
		`"username":"me@example.com","imap_host":"imap.example.com","imap_port":993,"smtp_host":"smtp.example.com",` +
		`"smtp_port":465,"smtp_security":"tls"}`
)

// releaseAt is when the release's rows were written.
var releaseAt = time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)

// releaseRows are the user's data as the release's hub and default manager wrote it to the database they share, in
// the release's columns: a paired phone and its credentials, settings, to-dos (a request in two pieces, one waiting
// for the other, and a done one from a chat), a conversation's cards and its search index, the knowledge index, the
// Inbox, and mail and connector credentials sealed with the manager's key. $1 is releaseAt.
var releaseRows = []string{
	// The hub's.
	`INSERT INTO devices (device_id, name, kind, apns_token, apns_env, topic, prefs, push_key, relay_url, relay_grant,
		credential, locale, features, registered_at, updated_at)
	VALUES ('device-iphone', 'iPhone', 'iphone', 'apns-token', 'production', 'com.example.persona', '` + releasePrefs + `',
		'push-key', 'https://relay.example.com', 'relay-grant', 'token-phone', 'ja', '{withdraw}', $1, $1)`,
	`INSERT INTO device_tokens (id, name, kind, role, token_hash, created_at, last_seen) VALUES
		('token-phone', 'iPhone', 'phone', 'full', 'hash-phone', $1, $1)`,
	`INSERT INTO device_tokens (id, name, kind, role, token_hash, created_at, machine_id) VALUES
		('token-link', 'Studio', 'link', 'full', 'hash-link', $1, 'studio')`,
	`INSERT INTO device_tokens (id, name, kind, role, token_hash, created_at, revoked_at) VALUES
		('token-old-watch', 'Watch', 'watch', 'answer', 'hash-old-watch', $1, $1)`,
	// A hub key: the release kept it in the shared settings table too, for a build from before hub_settings.
	`INSERT INTO hub_settings (key, value, updated_at) VALUES ('user_locale', '"ja"', $1)`,
	`INSERT INTO settings (key, value, updated_at) VALUES ('user_locale', '"ja"', $1)`,
	`INSERT INTO sent_messages (client_msg_id, machine_id, session_id, state, echo, created_at) VALUES
		('11111111-2222-4333-8444-000000000001', 'studio', 'session-1', 'delivered', '{"line":12}', $1)`,

	// The default manager's.
	`INSERT INTO settings (key, value, updated_at) VALUES
		('assistant.notes', '"Prefers window seats"', $1), ('assistant.main_tasks_quiet', 'true', $1)`,
	`INSERT INTO todos (id, title, notes, created_at, updated_at, origin, plan_id, due_date, remind_at, priority, project)
	VALUES ('todo-trip', 'Plan the Kyoto trip', 'December, three nights', $1, $1, 'conversation-main', 'plan-trip',
		'2026-12-01', $1::timestamptz + interval '1 day', 'high', 'kyoto-trip')`,
	`INSERT INTO todos (id, title, created_at, updated_at, origin, plan_id, part_of) VALUES
		('todo-book', 'Book the train', $1, $1, 'conversation-main', 'plan-trip', 'todo-trip')`,
	`INSERT INTO todos (id, title, created_at, updated_at, origin, plan_id, part_of, after_ids) VALUES
		('todo-pack', 'Pack', $1, $1, 'conversation-main', 'plan-trip', 'todo-trip', '{todo-book}')`,
	`INSERT INTO todos (id, title, created_at, updated_at, done_at, inbox_item, source) VALUES
		('todo-reply', 'Answer Alice about the train', $1, $1::timestamptz + interval '2 minutes',
		$1::timestamptz + interval '2 minutes', 'inbox-lark-1', '` + releaseTodoSource + `')`,
	`INSERT INTO task_plans (id, conversation, tasks, state, created_at, updated_at) VALUES
		('plan-trip', 'conversation-main', '` + releasePlan + `', 'started', $1, $1)`,
	`INSERT INTO assistant_feed (id, conversation, at, kind, ref, body) VALUES
		('feed-plan', 'conversation-main', $1, 'plan', 'plan-trip', '{}')`,
	`INSERT INTO assistant_feed (id, conversation, at, kind, ref, body, sent_at) VALUES
		('feed-message', 'conversation-main', $1::timestamptz + interval '1 minute', 'message', 'inbox-lark-1',
		'` + releaseSentCard + `', $1::timestamptz + interval '2 minutes')`,
	`INSERT INTO assistant_feed (id, conversation, at, kind, ref, body) VALUES
		('feed-receipt', 'conversation-main', $1::timestamptz + interval '3 minutes', 'receipt', 'todo-reply',
		'` + releaseReceipt + `')`,
	`INSERT INTO assistant_search_items (machine_id, session_id, seq, item_id, role, ts, body, folded) VALUES
		('studio', 'session-1', 3, 'item-3', 'user', $1, 'Find the Kyoto hotel booking', 'find the kyoto hotel booking')`,
	`INSERT INTO assistant_search_cursors (machine_id, session_id, history, after_seq, indexed_at) VALUES
		('studio', 'session-1', 'history-1', 3, $1)`,
	`INSERT INTO kb_entities (kind, id, name, importance, relevance, tags, one_line, updated_at) VALUES
		('people', 'alice', 'Alice Example', 'P1', 80, '{family}', 'Sister, lives in Osaka', $1),
		('projects', 'kyoto-trip', 'Kyoto trip', 'P2', 50, '{travel,family}', 'Planning the December trip', $1)`,
	`INSERT INTO inbox_items (id, data, updated_at, done_at) VALUES ('inbox-lark-1', '` + releaseLarkItem + `',
		$1::timestamptz + interval '2 minutes', $1::timestamptz + interval '2 minutes')`,
	`INSERT INTO inbox_items (id, data, updated_at) VALUES ('inbox-mail-1', '` + releaseMailItem + `', $1)`,
	`INSERT INTO mail_accounts (id, email, data, password_enc, created_at, updated_at) VALUES
		('mail-1', 'me@example.com', '` + releaseMailAccount + `', '` + releaseMailSealed + `', $1, $1)`,
	`INSERT INTO connector_secrets (connector, sealed, updated_at) VALUES ('examplechat', '` + releaseTokenSealed + `', $1)`,
}

// releaseTables are the tables releaseRows fill.
var releaseTables = []string{"devices", "device_tokens", "hub_settings", "settings", "sent_messages", "todos", "task_plans",
	"assistant_feed", "assistant_search_items", "assistant_search_cursors", "kb_entities", "inbox_items", "mail_accounts",
	"connector_secrets"}

// rowCounts are the tables' row counts.
func rowCounts(t *testing.T, d *DB, tables []string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range tables {
		var n int
		if err := d.pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		out[table] = n
	}
	return out
}

// sameJSON: a and b are the same JSON value (jsonb orders an object's keys its own way).
func sameJSON(t *testing.T, a []byte, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Errorf("%s: %v", a, err)
		return false
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

// An upgrade from the previous release keeps the user's data. A database the release's hub and default manager share
// (the release's migrations, and rows as it wrote them) passes the startup checks of today's hub and manager, which
// then open it as they do, migrating it to today's schema; and every row is still there, read through today's store
// as it was written: a paired phone and computer stay signed in, a revoked credential stays revoked, a delivered
// send keeps its receipt, the to-dos keep their fields and what they wait for, the conversation's cards and search
// index, the knowledge index, the Inbox and the settings are the same, and the sealed credentials still open with the
// manager's key. Old to-dos can still be changed.
func TestUpgradeFromThePreviousRelease(t *testing.T) {
	lists, err := filepath.Glob(releaseMigrationFiles)
	if err != nil || len(lists) == 0 {
		t.Fatalf("no release's migrations (%s): %v", releaseMigrationFiles, err)
	}
	for _, list := range lists {
		release := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(list), "release-"), "-migrations.txt")
		files := releaseMigrations(t, list)
		t.Run(release, func(t *testing.T) { upgradeFromRelease(t, files, false) })
		t.Run(release+"/legacy-ledger", func(t *testing.T) { upgradeFromRelease(t, files, true) })
	}
}

func upgradeFromRelease(t *testing.T, release fstest.MapFS, legacy bool) {
	ctx := context.Background()
	url := freshDatabase(t)
	old, err := Attach(ctx, url, AllSets)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err := old.migrateFrom(ctx, release); err != nil {
		t.Fatalf("the release's migrations: %v", err)
	}
	if legacy {
		// A pre-split record covers both tracks. After the split, a NULL part
		// covers only the matching file, even when its number was reused.
		if _, err := old.pool.Exec(ctx, `DELETE FROM schema_migrations WHERE name IN ('0428_manager_moved.sql','0071_sent_messages.sql');
			INSERT INTO schema_migrations (version, name) VALUES (71, '0071_sent_messages.sql');
			UPDATE schema_migrations SET part=NULL, version=428, name='0428_todo_source.sql',
				applied_at='2000-01-01T00:00:00Z' WHERE name='0429_todo_source.sql'`); err != nil {
			t.Fatal(err)
		}
		ledger, err := ReadMigrationLedger(ctx, old)
		if err != nil || !ledger.HasMigration(ManagerMigrationTrack(), "0429_todo_source.sql") ||
			ledger.HasMigration(HubMigrationTrack(), "0429_todo_source.sql") {
			t.Fatalf("legacy ledger classification: %v", err)
		}
	}
	for i, q := range releaseRows {
		if _, err := old.pool.Exec(ctx, q, releaseAt); err != nil {
			t.Fatalf("release row %d: %v\n%s", i, err, q)
		}
	}
	before := rowCounts(t, old, releaseTables)
	old.Close()

	// What the hub and the manager check before they write anything.
	hubPolicy := CurrentCompatibility(HubMigrationTrack())
	if err := RequireMigrationCompatibility(ctx, url, hubPolicy); err != nil {
		t.Fatalf("today's hub refuses the release's database: %v", err)
	}
	if err := RequireExistingManagerCompatibility(ctx, url, true); err != nil {
		t.Fatalf("today's manager refuses the release's database: %v", err)
	}
	hub, err := Open(ctx, url, HubSet, WithMigrationCompatibility(hubPolicy))
	if err != nil {
		t.Fatalf("today's hub opening the release's database: %v", err)
	}
	defer hub.Close()
	manager, err := Open(ctx, url, ManagerSet)
	if err != nil {
		t.Fatalf("today's manager opening the release's database: %v", err)
	}
	defer manager.Close()
	manager.UseTodoState(testTodoState) // as the manager wires its to-do state machine (connectTestDB does the same)

	var want []string
	if legacy {
		// Check the physical repair, not just the normalized read snapshot.
		var repaired bool
		if err := manager.pool.QueryRow(ctx, `SELECT EXISTS (SELECT FROM schema_migrations
			WHERE part IS NULL AND version=429 AND name='0429_todo_source.sql' AND applied_at='2000-01-01T00:00:00Z')
			AND EXISTS (SELECT FROM schema_migrations WHERE part='manager' AND version=428 AND name='0428_manager_moved.sql')`).Scan(&repaired); err != nil || !repaired {
			t.Fatalf("renumbered history was not preserved: %v", err)
		}
		want = append(want, "0071_sent_messages.sql -", "0429_todo_source.sql -")
	}
	for part, names := range setFiles(t) {
		for _, name := range names {
			if legacy && (name == "0071_sent_messages.sql" || name == "0429_todo_source.sql") {
				continue
			}
			want = append(want, name+" "+part)
		}
	}
	sort.Strings(want)
	if got := records(t, manager); !slices.Equal(got, want) {
		t.Fatalf("migrations recorded after the upgrade:\n%v\nwant all of this build's:\n%v", got, want)
	}
	// No table may lose a row. One may gain rows the upgrade itself writes (today's build notes in hub_settings since when
	// it mirrors its keys for an older build, syncOlderHub); every row the release had is checked field by field below.
	after := rowCounts(t, manager, releaseTables)
	for table, n := range before {
		if after[table] < n {
			t.Errorf("%s lost rows in the upgrade: %d before, %d after", table, n, after[table])
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	t.Run("hub", func(t *testing.T) { releaseHubData(t, hub) })
	t.Run("manager", func(t *testing.T) { releaseManagerData(t, manager) })
}

// releaseHubData checks the hub's releaseRows through today's hub store.
func releaseHubData(t *testing.T, hub *DB) {
	ctx := context.Background()
	devices, err := hub.Devices(ctx)
	if err != nil || len(devices) != 1 {
		t.Fatalf("devices %+v: %v", devices, err)
	}
	d := devices[0]
	if d.DeviceID != "device-iphone" || d.Name != "iPhone" || d.Kind != "iphone" || d.APNSToken != "apns-token" ||
		d.APNSEnv != "production" || d.Topic != "com.example.persona" || d.PushKey != "push-key" ||
		d.RelayURL != "https://relay.example.com" || d.RelayGrant != "relay-grant" || d.Credential != "token-phone" ||
		d.Locale != "ja" || !slices.Equal(d.Features, []string{"withdraw"}) || !d.RegisteredAt.Equal(releaseAt) {
		t.Errorf("device %+v", d)
	}
	if !sameJSON(t, d.Prefs, releasePrefs) {
		t.Errorf("device prefs %s", d.Prefs)
	}

	// The paired phone and computer stay signed in, with what they could do; a revoked credential stays revoked.
	phone, err := hub.DeviceTokenByHash(ctx, "hash-phone")
	if err != nil || phone == nil || phone.ID != "token-phone" || phone.Kind != "phone" || phone.Role != "full" ||
		phone.Scopes != nil || phone.ExpiresAt != nil || phone.LastSeen == nil || !phone.LastSeen.Equal(releaseAt) {
		t.Errorf("the phone's credential %+v: %v", phone, err)
	}
	link, err := hub.DeviceTokenByHash(ctx, "hash-link")
	if err != nil || link == nil || link.ID != "token-link" || link.Role != "full" || link.MachineID != "studio" || link.ExpiresAt != nil {
		t.Errorf("the computer's credential %+v: %v", link, err)
	}
	if watch, err := hub.DeviceTokenByHash(ctx, "hash-old-watch"); err != nil || watch != nil {
		t.Errorf("a revoked credential signs in: %+v %v", watch, err)
	}
	if tokens, err := hub.DeviceTokens(ctx); err != nil || len(tokens) != 3 {
		t.Errorf("device tokens %+v: %v", tokens, err)
	}

	var locale string
	if ok, err := hub.Setting(ctx, "user_locale", &locale); err != nil || !ok || locale != "ja" {
		t.Errorf("hub setting user_locale = %q %v %v", locale, ok, err)
	}
	if state, err := hub.SendState(ctx, "11111111-2222-4333-8444-000000000001"); err != nil || state != "delivered" {
		t.Errorf("a delivered send's receipt is %q: %v (a retry would send it again)", state, err)
	}
}

// releaseManagerData checks the default manager's releaseRows through today's manager store.
func releaseManagerData(t *testing.T, manager *DB) {
	ctx := context.Background()
	var notes string
	var quiet bool
	if ok, err := manager.Setting(ctx, "assistant.notes", &notes); err != nil || !ok || notes != "Prefers window seats" {
		t.Errorf("setting assistant.notes = %q %v %v", notes, ok, err)
	}
	if ok, err := manager.Setting(ctx, "assistant.main_tasks_quiet", &quiet); err != nil || !ok || !quiet {
		t.Errorf("setting assistant.main_tasks_quiet = %v %v %v", quiet, ok, err)
	}

	if todos, err := manager.ListTodos(ctx); err != nil || len(todos) != 4 {
		t.Fatalf("%d to-dos: %v", len(todos), err)
	}
	trip, err := manager.GetTodo(ctx, "todo-trip")
	if err != nil || trip.Title != "Plan the Kyoto trip" || trip.Notes != "December, three nights" || trip.DoneAt != nil ||
		trip.Origin != "conversation-main" || trip.PlanID != "plan-trip" || trip.Priority != "high" || trip.Project != "kyoto-trip" ||
		trip.DueDate == nil || !trip.DueDate.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) ||
		trip.RemindAt == nil || !trip.RemindAt.Equal(releaseAt.Add(24*time.Hour)) || !trip.CreatedAt.Equal(releaseAt) {
		t.Errorf("to-do todo-trip %+v: %v", trip, err)
	}
	pack, err := manager.GetTodo(ctx, "todo-pack")
	if err != nil || pack.Title != "Pack" || pack.PartOf != "todo-trip" || !slices.Equal(pack.After, []string{"todo-book"}) || pack.DoneAt != nil {
		t.Errorf("to-do todo-pack %+v: %v", pack, err)
	}
	reply, err := manager.GetTodo(ctx, "todo-reply")
	if err != nil || reply.DoneAt == nil || !reply.DoneAt.Equal(releaseAt.Add(2*time.Minute)) || reply.InboxItem != "inbox-lark-1" {
		t.Errorf("to-do todo-reply %+v: %v", reply, err)
	}
	var source []byte
	if err := manager.pool.QueryRow(ctx, `SELECT source FROM todos WHERE id = 'todo-reply'`).Scan(&source); err != nil ||
		!sameJSON(t, source, releaseTodoSource) {
		t.Errorf("to-do todo-reply's source %s: %v", source, err)
	}
	plan, err := manager.TaskPlan(ctx, "plan-trip")
	if err != nil || plan == nil || plan.State != "started" || plan.Conversation != "conversation-main" || !sameJSON(t, plan.Tasks, releasePlan) {
		t.Errorf("plan %+v: %v", plan, err)
	}

	feed, err := manager.Feed(ctx, "conversation-main", time.Time{}, 50)
	if err != nil || len(feed) != 3 {
		t.Fatalf("the conversation's cards %+v: %v", feed, err)
	}
	for i, want := range []struct{ id, kind, ref, body string }{
		{"feed-plan", "plan", "plan-trip", `{}`},
		{"feed-message", "message", "inbox-lark-1", releaseSentCard},
		{"feed-receipt", "receipt", "todo-reply", releaseReceipt},
	} {
		if f := feed[i]; f.ID != want.id || f.Kind != want.kind || f.Ref != want.ref || !sameJSON(t, f.Body, want.body) {
			t.Errorf("card %d %+v (body %s), want %+v", i, f, f.Body, want)
		}
	}
	hits, err := manager.SearchAssistantItems(ctx, []string{"studio"}, []string{"session-1"}, []string{"kyoto"}, 5)
	if err != nil || len(hits) != 1 || hits[0].ItemID != "item-3" || hits[0].Body != "Find the Kyoto hotel booking" || !hits[0].TS.Equal(releaseAt) {
		t.Errorf("searching the conversation %+v: %v", hits, err)
	}
	cursors, err := manager.SearchCursors(ctx)
	if err != nil || len(cursors) != 1 || cursors[0].History != "history-1" || cursors[0].AfterSeq != 3 {
		t.Errorf("search cursors %+v: %v", cursors, err)
	}

	entities, err := manager.KBEntities(ctx, "", "family", 10)
	if err != nil || len(entities) != 2 {
		t.Fatalf("knowledge index %+v: %v", entities, err)
	}
	if e := entities[0]; e.Kind != "people" || e.ID != "alice" || e.Name != "Alice Example" || e.Importance != "P1" || e.Relevance != 80 ||
		!slices.Equal(e.Tags, []string{"family"}) || e.OneLine != "Sister, lives in Osaka" || e.UpdatedAt == nil || !e.UpdatedAt.Equal(releaseAt) {
		t.Errorf("knowledge entity %+v", e)
	}
	if e := entities[1]; e.Kind != "projects" || e.ID != "kyoto-trip" || !slices.Equal(e.Tags, []string{"travel", "family"}) {
		t.Errorf("knowledge entity %+v", e)
	}

	inbox := map[string][]byte{}
	if err := manager.InboxItems(ctx, time.Time{}, func(raw []byte) error {
		var item struct {
			ID string `json:"id"`
		}
		err := json.Unmarshal(raw, &item)
		inbox[item.ID] = raw
		return err
	}); err != nil || len(inbox) != 2 {
		t.Fatalf("Inbox %d items: %v", len(inbox), err)
	}
	for id, want := range map[string]string{"inbox-lark-1": releaseLarkItem, "inbox-mail-1": releaseMailItem} {
		if !sameJSON(t, inbox[id], want) {
			t.Errorf("Inbox item %s:\n%s\nwant\n%s", id, inbox[id], want)
		}
	}

	accounts, err := manager.MailAccounts(ctx)
	if err != nil || len(accounts) != 1 || accounts[0].ID != "mail-1" || accounts[0].Email != "me@example.com" || accounts[0].OAuthEnc != "" {
		t.Fatalf("mail accounts %+v: %v", accounts, err)
	}
	if !sameJSON(t, accounts[0].Data, releaseMailAccount) {
		t.Errorf("mail account %s", accounts[0].Data)
	}
	if plain, err := secretkey.OpenWith([]byte(releaseKey), accounts[0].PasswordEnc); err != nil || plain != releaseMailSecret {
		t.Errorf("the mail password opens to %q: %v", plain, err)
	}
	sealed, ok, err := manager.ConnectorSecret(ctx, "examplechat")
	if err != nil || !ok {
		t.Fatalf("connector secret %v %v", ok, err)
	}
	if plain, err := secretkey.OpenWith([]byte(releaseKey), sealed); err != nil || plain != releaseTokenSecret {
		t.Errorf("the connector secret opens to %q: %v", plain, err)
	}

	// Today's writes take the release's rows: the piece that waited is done after the one it waited for.
	done := true
	for _, id := range []string{"todo-book", "todo-pack"} {
		if row, err := manager.UpdateTodo(ctx, id, nil, nil, &done, releaseAt.Add(time.Hour)); err != nil || row.DoneAt == nil {
			t.Fatalf("marking %s done: %+v %v", id, row, err)
		}
	}
}
