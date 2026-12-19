package db

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"path"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestPersonalTodoDetailsAndLedgerEditRollBackTogether(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	todo := TodoRow{ID: "legacy-note", Title: "An existing note", CreatedAt: now, UpdatedAt: now}
	if err := d.CreateTodo(ctx, todo); err != nil {
		t.Fatal(err)
	}
	_, err := d.EditTodo(ctx, todo.ID, TodoEdit{
		Title: new("A changed title"), PersonalFields: &PersonalTodoFieldsEdit{Checklist: json.RawMessage(`{`)},
	}, now)
	if err == nil {
		t.Fatal("invalid JSONB unexpectedly committed")
	}
	item, err := d.GetTodo(ctx, todo.ID)
	if err != nil || item.Title != todo.Title {
		t.Fatalf("ledger row after rollback: %+v, %v", item, err)
	}
	details, err := d.PersonalTodoDetails(ctx, []string{todo.ID})
	if err != nil || len(details) != 0 {
		t.Fatalf("checklist details after rollback: %+v, %v", details, err)
	}
}

func TestPersonalTodoMigration(t *testing.T) {
	files, err := fs.Glob(migrations, "migrations/manager/*_personal_todos.sql")
	if err != nil || len(files) != 1 {
		t.Fatalf("personal to-do manager migration: %v, %v", files, err)
	}
	if !slices.Contains(ManagerTables(), "pt_items") || slices.Contains(HubTables(), "pt_items") {
		t.Fatal("pt_items must belong to the manager")
	}
	version, err := migrationVersion(path.Base(files[0]))
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	d, err := Attach(ctx, freshDatabase(t), ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v < version }, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO todos (id, title) VALUES ('legacy-item', 'An existing note')`); err != nil {
		t.Fatal(err)
	}
	const read = `SELECT to_jsonb(todos) FROM todos WHERE id = 'legacy-item'`
	var before, after []byte
	if err := d.pool.QueryRow(ctx, read).Scan(&before); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	row := TodoRow{ID: "personal-item", Title: "Buy milk", CreatedAt: now, UpdatedAt: now}
	if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{}); err == nil {
		t.Fatal("capture succeeded without its membership table")
	}
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM todos WHERE id = $1)`, row.ID).Scan(&exists); err != nil || exists {
		t.Fatalf("failed capture left a todo: %v, %v", exists, err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v <= version }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, read).Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy row after upgrade = %s, want %s, err = %v", after, before, err)
	}
	if _, err := d.pool.Exec(ctx, `INSERT INTO pt_items (todo_id) VALUES ('legacy-item')`); err != nil {
		t.Fatal(err)
	}
	detailFiles, err := fs.Glob(migrations, "migrations/manager/*_personal_todo_details.sql")
	if err != nil || len(detailFiles) != 1 {
		t.Fatalf("personal checklist details migration: %v, %v", detailFiles, err)
	}
	detailVersion, err := migrationVersion(path.Base(detailFiles[0]))
	if err != nil {
		t.Fatal(err)
	}
	// The details arrive late, after every other migration; the storage checks on their tables (#21857) can only come
	// with them or after, never before, so they stay out of the earlier pass too.
	checkFiles, err := fs.Glob(migrations, "migrations/manager/*_personal_todo_storage_checks.sql")
	if err != nil || len(checkFiles) != 1 {
		t.Fatalf("personal to-do storage checks migration: %v, %v", checkFiles, err)
	}
	checkVersion, err := migrationVersion(path.Base(checkFiles[0]))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return v != detailVersion && v != checkVersion }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, read).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := d.migrateFrom(ctx, buildOf(t, func(v int64) bool { return true }, nil)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, read).Scan(&after); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("legacy row after checklist details upgrade = %s, want %s, err = %v", after, before, err)
	}
	if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{}); err != nil {
		t.Fatal(err)
	}
	ids := []string{"legacy-item", row.ID}
	details, err := d.PersonalTodoDetails(ctx, ids)
	if err != nil || len(details) != 2 {
		t.Fatalf("personal details = %v, err = %v", details, err)
	}
	for _, id := range ids {
		fields := details[id]
		if fields.Section != "" || string(fields.Checklist) != "[]" || string(fields.Handoffs) != "[]" ||
			string(fields.MaterialReceipts) != "{}" {
			t.Fatalf("defaults for %s = %+v", id, fields)
		}
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM todos WHERE id = ANY($1)`, ids); err != nil {
		t.Fatal(err)
	}
	if details, err := d.PersonalTodoDetails(ctx, ids); err != nil || len(details) != 0 {
		t.Fatalf("details after deletion = %v, err = %v", details, err)
	}
}

func TestMergePersonalTodoMaterialReceipts(t *testing.T) {
	const key = "https://docs.feishu.cn/docx/Doc"
	decode := func(t *testing.T, raw json.RawMessage) map[string]personalTodoMaterialReceipt {
		t.Helper()
		var receipts map[string]personalTodoMaterialReceipt
		if err := json.Unmarshal(raw, &receipts); err != nil {
			t.Fatal(err)
		}
		return receipts
	}

	t.Run("late verified receipt keeps stored evidence", func(t *testing.T) {
		stored := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc?from=new",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r2","digest_id":"digest-2",
			"verified_at":"2026-12-11T13:01:00Z"}}`)
		late := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc?from=old",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r1","digest_id":"digest-1",
			"verified_at":"2026-12-11T04:00:00Z"}}`)
		got, err := mergePersonalTodoMaterialReceipts(stored, late)
		if err != nil {
			t.Fatal(err)
		}
		doc := decode(t, got)[key]
		if doc.ReadRevision != "r2" || doc.DigestID != "digest-2" || doc.URL != "https://docs.feishu.cn/docx/Doc?from=new" {
			t.Fatalf("late receipt regressed stored evidence: %+v", doc)
		}
	})

	t.Run("unverified receipt never replaces a verified one", func(t *testing.T) {
		stored := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc?from=new",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r2","digest_id":"digest-2",
			"verified_at":"2026-12-11T13:01:00Z"}}`)
		unverified := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc"}}`)
		got, err := mergePersonalTodoMaterialReceipts(stored, unverified)
		if err != nil {
			t.Fatal(err)
		}
		doc := decode(t, got)[key]
		if doc.ReadRevision != "r2" || doc.DigestID != "digest-2" || doc.URL != "https://docs.feishu.cn/docx/Doc?from=new" {
			t.Fatalf("unverified receipt replaced a verified one: %+v", doc)
		}
	})

	t.Run("new source is added", func(t *testing.T) {
		stored := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc"}}`)
		fresh := json.RawMessage(`{"https://docs.larksuite.com/wiki/New":{"url":"https://docs.larksuite.com/wiki/New",
			"canonical_ref":"https://docs.larksuite.com/wiki/New"}}`)
		got, err := mergePersonalTodoMaterialReceipts(stored, fresh)
		if err != nil {
			t.Fatal(err)
		}
		receipts := decode(t, got)
		if len(receipts) != 2 || receipts["https://docs.larksuite.com/wiki/New"].CanonicalRef == "" {
			t.Fatalf("new source was not added: %+v", receipts)
		}
	})

	t.Run("revision advances without timestamps", func(t *testing.T) {
		first := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r1"}}`)
		second := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r2"}}`)
		advanced, err := mergePersonalTodoMaterialReceipts(first, second)
		if err != nil {
			t.Fatal(err)
		}
		if got := decode(t, advanced)[key].ReadRevision; got != "r2" {
			t.Fatalf("revision did not advance: %q", got)
		}
		late := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r1"}}`)
		kept, err := mergePersonalTodoMaterialReceipts(advanced, late)
		if err != nil {
			t.Fatal(err)
		}
		if got := decode(t, kept)[key].ReadRevision; got != "r2" {
			t.Fatalf("late r1 regressed r2 without timestamps: %q", got)
		}
	})

	t.Run("lower revision never wins through a later timestamp", func(t *testing.T) {
		stored := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"rev:2",
			"verified_at":"2026-12-11T04:00:00Z"}}`)
		lower := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"rev:1",
			"verified_at":"2026-12-11T13:01:00Z"}}`)
		got, err := mergePersonalTodoMaterialReceipts(stored, lower)
		if err != nil {
			t.Fatal(err)
		}
		if doc := decode(t, got)[key]; doc.ReadRevision != "rev:2" || doc.VerifiedAt == nil || !doc.VerifiedAt.Equal(time.Date(2026, 12, 11, 4, 0, 0, 0, time.UTC)) {
			t.Fatalf("lower revision won through a later timestamp: %+v", doc)
		}
	})

	t.Run("opaque revisions keep timestamp ordering", func(t *testing.T) {
		stored := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"sha-new",
			"verified_at":"2026-12-11T13:01:00Z"}}`)
		stale := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"sha-old",
			"verified_at":"2026-12-11T04:00:00Z"}}`)
		got, err := mergePersonalTodoMaterialReceipts(stored, stale)
		if err != nil {
			t.Fatal(err)
		}
		if doc := decode(t, got)[key]; doc.ReadRevision != "sha-new" {
			t.Fatalf("stale opaque revision regressed stored evidence: %+v", doc)
		}
	})

	t.Run("unknown fields are preserved", func(t *testing.T) {
		stored := json.RawMessage(`{"` + key + `":{"url":"https://docs.feishu.cn/docx/Doc",
			"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r2","source_note":"kept"}}`)
		fresh := json.RawMessage(`{"https://docs.larksuite.com/wiki/New":{"url":"https://docs.larksuite.com/wiki/New",
			"canonical_ref":"https://docs.larksuite.com/wiki/New","source_note":"new"}}`)
		got, err := mergePersonalTodoMaterialReceipts(stored, fresh)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]map[string]any
		if err := json.Unmarshal(got, &raw); err != nil {
			t.Fatal(err)
		}
		if raw[key]["source_note"] != "kept" || raw["https://docs.larksuite.com/wiki/New"]["source_note"] != "new" {
			t.Fatalf("unknown fields were dropped: %s", got)
		}
	})
}

func TestPersonalTodoStrictReceiptPrecedence(t *testing.T) {
	const canonical = "https://docs.feishu.cn/docx/Material"
	earlier := time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)
	later := earlier.Add(time.Hour)
	for _, test := range []struct {
		name, prior, incoming, digest, wantRevision, wantDigest string
		stamp, wantStamp                                        *time.Time
	}{
		{"lower bare number", "142", "141", "new", "142", "digest-2", &later, &earlier},
		{"higher but unverified", "r142", "r143", "unverified-143", "r142", "digest-2", nil, &earlier},
		{"same revision missing digest", "r2", "r2", "", "r2", "digest-2", &later, &later},
		{"same normalized revision missing digest", "r2", "rev-002", "", "rev-002", "digest-2", &later, &later},
		{"higher revision missing digest", "r2", "r3", "", "r3", "", &later, &later},
		{"mixed prefixes lower", "rev-142", "v141", "new", "rev-142", "digest-2", &later, &earlier},
		{"mixed prefixes higher", "v142", "rev:143", "", "rev:143", "", &earlier, &earlier},
		{"higher number beyond native range", "r99999999999999999999", "rev100000000000000000000", "", "rev100000000000000000000", "", &earlier, &earlier},
		{"same opaque revision and timestamp retain evidence", "commit-a", "commit-a", "", "commit-a", "digest-2", &earlier, &earlier},
		{"same opaque revision at new timestamp drops old evidence", "commit-a", "commit-a", "", "commit-a", "", &later, &later},
		{"new opaque revision drops old evidence", "commit-a", "commit-b", "", "commit-b", "", &later, &later},
		{"equal freshness across URLs", "r2", "r2", "other-digest", "r2", "digest-2", &earlier, &earlier},
	} {
		t.Run(test.name, func(t *testing.T) {
			wiki := "https://docs.feishu.cn/wiki/Material"
			stored, err := json.Marshal(map[string]personalTodoMaterialReceipt{wiki: {
				URL: wiki, CanonicalRef: " " + canonical + "?from=wiki ", ReadRevision: test.prior, DigestID: "digest-2", VerifiedAt: &earlier,
			}})
			if err != nil {
				t.Fatal(err)
			}
			incoming, err := json.Marshal(map[string]personalTodoMaterialReceipt{canonical: {
				URL: canonical, CanonicalRef: canonical, ReadRevision: test.incoming, DigestID: test.digest, VerifiedAt: test.stamp,
			}})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := mergePersonalTodoMaterialReceipts(stored, incoming)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]personalTodoMaterialReceipt
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			receipt := got[canonical]
			if len(got) != 1 || receipt.ReadRevision != test.wantRevision || receipt.DigestID != test.wantDigest ||
				receipt.VerifiedAt == nil || !receipt.VerifiedAt.Equal(*test.wantStamp) || len(receipt.URLAliases) != 1 {
				t.Fatalf("stored receipt regressed or duplicated: %s", raw)
			}
			reversed, err := mergePersonalTodoMaterialReceipts(incoming, stored)
			if err != nil || !bytes.Equal(raw, reversed) {
				t.Fatalf("receipt merge depends on delivery order: %s vs %s, %v", raw, reversed, err)
			}
			replay, err := mergePersonalTodoMaterialReceipts(raw, incoming)
			if err != nil || !bytes.Equal(raw, replay) {
				t.Fatalf("receipt replay changed data: %s vs %s, %v", raw, replay, err)
			}
		})
	}
}

func TestPersonalTodoMaterialThreeAliases(t *testing.T) {
	const ref = "https://docs.feishu.cn/docx/Canonical"
	const first = `{"a":{"url":"https://docs.feishu.cn/wiki/a","canonical_ref":"` + ref + `","read_revision":"r2","digest_id":"digest-a","hint":"z","extra":{"b":2}}}`
	const second = `{"b":{"url":"https://docs.feishu.cn/wiki/b","canonical_ref":"` + ref + `","read_revision":"r2","digest_id":"digest-b","hint":"a","extra":{"b":1}}}`
	const third = `{"c":{"url":"https://docs.feishu.cn/wiki/c","canonical_ref":"` + ref + `","read_revision":"rev-02","hint":"","extra":null}}`
	join := func(left, right json.RawMessage) json.RawMessage {
		t.Helper()
		joined, err := mergePersonalTodoMaterialReceipts(left, right)
		if err != nil {
			t.Fatal(err)
		}
		return joined
	}
	values := []json.RawMessage{json.RawMessage(first), json.RawMessage(second), json.RawMessage(third)}
	want := join(join(values[0], values[1]), values[2])
	for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
		left, middle, right := values[order[0]], values[order[1]], values[order[2]]
		for _, result := range []json.RawMessage{join(join(left, middle), right), join(left, join(middle, right))} {
			if !bytes.Equal(want, result) || !bytes.Equal(result, join(result, result)) {
				t.Fatalf("permutation %v produced %s, want %s", order, result, want)
			}
		}
	}
	var fields map[string]map[string]json.RawMessage
	if err := json.Unmarshal(want, &fields); err != nil {
		t.Fatal(err)
	}
	row := fields[ref]
	if len(fields) != 1 || string(row["url"]) != `"https://docs.feishu.cn/wiki/c"` ||
		string(row["digest_id"]) != `"digest-a"` || string(row["hint"]) != `"a"` ||
		string(row["extra"]) != `{"b":1}` || string(row["url_aliases"]) != `["https://docs.feishu.cn/wiki/a","https://docs.feishu.cn/wiki/b"]` {
		t.Fatalf("unexpected aggregate: %s", want)
	}
}

func TestPersonalTodoMaterialRevisionClasses(t *testing.T) {
	const ref = "https://docs.feishu.cn/docx/Canonical"
	early := time.Date(2026, 12, 11, 2, 0, 0, 0, time.UTC)
	middle, late := early.Add(time.Hour), early.Add(2*time.Hour)
	for _, test := range []struct {
		name, revision, digest string
		revisions              [3]string
		times                  [3]*time.Time
	}{
		{name: "trimmed opaque", revision: "alpha", digest: "dA", revisions: [3]string{" alpha", "Beta", "alpha "}},
		{name: "normalized numeric", revision: "rev:01", digest: "dA", revisions: [3]string{" r1 ", "rev:01", "rev:01 "}, times: [3]*time.Time{&early, &middle, &late}},
		{name: "opaque timestamp boundary", revision: "sha-a", revisions: [3]string{"sha-a", "sha-b", "sha-a"}, times: [3]*time.Time{&early, &middle, &late}},
		{name: "blank revision timestamp boundary", revisions: [3]string{"", "   ", "\t"}, times: [3]*time.Time{&early, &middle, &late}},
	} {
		t.Run(test.name, func(t *testing.T) {
			join := func(left, right json.RawMessage) json.RawMessage {
				t.Helper()
				out, err := mergePersonalTodoMaterialReceipts(left, right)
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			var values [3]json.RawMessage
			for index, revision := range test.revisions {
				raw, err := json.Marshal(map[string]personalTodoMaterialReceipt{"input": {
					URL:          " https://docs.feishu.cn/wiki/" + []string{"a", "b", "c"}[index] + " ",
					CanonicalRef: ref, ReadRevision: revision, VerifiedAt: test.times[index],
					DigestID: []string{" dA ", "dB", " "}[index],
				}})
				if err != nil {
					t.Fatal(err)
				}
				values[index] = raw
			}
			want := join(join(values[0], values[1]), values[2])
			var receipts map[string]personalTodoMaterialReceipt
			if err := json.Unmarshal(want, &receipts); err != nil {
				t.Fatal(err)
			}
			row := receipts[ref]
			if row.URL != "https://docs.feishu.cn/wiki/c" || row.ReadRevision != test.revision || row.DigestID != test.digest {
				t.Fatalf("unexpected winner: %s", want)
			}
			for _, order := range [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}} {
				left, middle, right := values[order[0]], values[order[1]], values[order[2]]
				for _, got := range []json.RawMessage{join(join(left, middle), right), join(left, join(middle, right))} {
					if !bytes.Equal(got, want) {
						t.Fatalf("permutation %v produced %s, want %s", order, got, want)
					}
				}
			}
		})
	}
}

func TestNormalizePersonalTodoMaterialRefQuery(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"https://WWW.YouTube.com/watch/?v=b&from=chat#t=2", "https://www.youtube.com/watch?v=b"},
		{"https://news.ycombinator.com/item?gclid=x&id=91", "https://news.ycombinator.com/item?id=91"},
		{"https://example.com/pages/viewpage.action?UTM_SOURCE=x&pageId=24&fbclid=y", "https://example.com/pages/viewpage.action?pageId=24"},
		{"https://example.com/index.php?title=One%20Two&spm=1", "https://example.com/index.php?title=One+Two"},
		{"https://example.com/?z=&tag=p&b=x%2By&tag=a&tag=p&flag", "https://example.com?b=x%2By&flag=&tag=a&tag=p&tag=p&z="},
		{"https://example.com/?tag=a&tag=p&tag=p&flag=&z=&b=x%2by", "https://example.com?b=x%2By&flag=&tag=a&tag=p&tag=p&z="},
		{"https://example.com/?v=1&format=x;y&x=%FF&opaque=%oops&from=old", "https://example.com?format=x%3By&opaque=%25oops&v=1&x=%FF"},
		{"https://h/p?bad=%zz &from=x", "https://h/p?bad=%25zz+"},
		{"HTTPS://H/p?bad%zz=%zz%20%7a&bad%25zz=a b&FROM=%zz  ", "https://h/p?bad%25zz=%25zz+z&bad%25zz=a+b"},
		{"https://h/p?bad=x\x00y&from=x\t", "https://h/p?bad=x\x00y&from=x"},
		{"https://h/a%2F/?a=%0A&from=x", "https://h/a%2F?a=%0A"},
		{"HTTPS://H:443/p%2f?v=B", "https://h/p%2f?v=B"},
		{"http://H:80/p%2F?v=B", "http://h/p%2F?v=B"},
		{"https://H:8443/p%2F?v=B", "https://h:8443/p%2F?v=B"},
		{"HTTPS://WWW.GitHub.com/Acme/Example/pull/007/?utm_source=chat", "https://github.com/acme/example/pull/7"},
		{"http://www.github.com/Acme/Example/issues/7/?from=chat", "https://github.com/acme/example/issues/7"},
		{"https://github.com/acme/example/pull/7?commit_id=A", "https://github.com/acme/example/pull/7?commit_id=A"},
		{"https://github.com/acme/example/pull/7/files/?tag=z&commit_id=A&tag=a&from=chat", "https://github.com/acme/example/pull/7/files?commit_id=A&tag=a&tag=z"},
		{"https://github.com/acme/example/pull/7/commits/AbC%2F?commit_id=B", "https://github.com/acme/example/pull/7/commits/AbC%2F?commit_id=B"},
		{"https://docs.feishu.cn/docx/Doc?from=chat&v=1", "https://docs.feishu.cn/docx/Doc"},
		{"https://docs.LarkSuite.com/wiki/Doc/?from=new&id=1", "https://docs.larksuite.com/wiki/Doc"},
		{"https://larkoffice.com/minutes/Doc?from=old", "https://larkoffice.com/minutes/Doc"},
		{"https://feishu.cn/wiki/space?id=1", "https://feishu.cn/wiki/space?id=1"},
		{"https://feishu.cn.example.com/docx/Doc?id=1", "https://feishu.cn.example.com/docx/Doc?id=1"},
		{" opaque:source?group=one ", "opaque:source?group=one"},
	} {
		if got := NormalizePersonalTodoMaterialRef(test.input); got != test.want {
			t.Errorf("normalize(%q) = %q, want %q", test.input, got, test.want)
		}
		if got := NormalizePersonalTodoMaterialRef(test.want); got != test.want {
			t.Errorf("normalize(%q) = %q on second pass", test.want, got)
		}
	}
}

func TestPersonalTodoMaterialQueryMergeLaws(t *testing.T) {
	const trials = 20_000
	random := rand.New(rand.NewPCG(29832, 9))
	sources := [][3]string{
		{"https://www.youtube.com/watch?v=one&tag=a&tag=z", "https://www.youtube.com/watch?tag=z&tag=a&v=one&utm_source=sample", "https://www.youtube.com/watch"},
		{"https://www.youtube.com/watch?v=two", "https://www.youtube.com/watch?gclid=sample&v=two", "https://www.youtube.com/watch"},
		{"https://news.ycombinator.com/item?id=10", "https://news.ycombinator.com/item?from=chat&id=10", "https://news.ycombinator.com/item"},
		{"https://news.ycombinator.com/item?id=11", "https://news.ycombinator.com/item?id=11&spm=sample", "https://news.ycombinator.com/item"},
		{"https://github.com/acme/example/pull/7/files?commit_id=A", "https://github.com/acme/example/pull/7/files?utm_medium=example&commit_id=A", "https://github.com/acme/example/pull/7"},
		{"https://github.com/acme/example/pull/7/files?commit_id=B", "https://github.com/acme/example/pull/7/files?from=chat&commit_id=B", "https://github.com/acme/example/pull/7"},
		{"HTTPS://WWW.GITHUB.COM/Acme/Example/pull/7", "http://github.com/acme/example/pull/007?spm=x", "https://github.com/acme/example/pull/7"},
		{"https://github.com/acme/example/pull/7/commits/AbC?commit_id=A", "https://github.com/acme/example/pull/7/commits/AbC?commit_id=A&gclid=x", "https://github.com/acme/example/pull/7"},
		{"https://github.com:443/acme/example/pull/7/files?commit_id=A", "https://github.com/acme/example/pull/7/files?commit_id=A", "https://github.com/acme/example/pull/7"},
		{"https://github.com:8443/acme/example/pull/7/files?commit_id=B", "https://github.com:8443/acme/example/pull/7/files?commit_id=B&from=chat", "https://github.com/acme/example/pull/7"},
		{"HTTPS://H:443/p%2F?v=B", "https://h/p%2F?v=B&from=chat", "https://h/p"},
		{"https://gitlab.com/Group/Sub/App/merge_requests/42/diffs?commit_id=A", "https://gitlab.com/group/sub/app/-/merge_requests/42/diffs?commit_id=A", "https://gitlab.com/group/sub/app/-/merge_requests/42"},
		{"https://www.gitlab.com:443/group/app/merge_requests/42/diffs?commit_id=B", "https://www.gitlab.com/group/app/merge_requests/42/diffs?commit_id=B&from=chat", "https://gitlab.com/group/app/-/merge_requests/42/diffs?commit_id=A"},
		{"https://forge.example:8443/acme/app/pulls/42/files?commit_id=B", "https://forge.example:8443/acme/app/pulls/42/files?from=chat&commit_id=B", "https://forge.example/acme/app/pulls/42"},
		{"https://h/p?bad=%zz &from=x", " HTTPS://H/p?bad=%25zz+&utm_medium=example \t", "https://h/p"},
		{"https://h/p?bad=x\x00y&from=x", "https://h/p?bad=x\x00y&from=x\t", "https://h/p?bad=x\x00y&from=x"},
		{"https://h/p?bad=%zz&from=x ", "HTTPS://H/p?from=x&bad=%25zz", "https://h/p"},
		{"https://docs.feishu.cn/docx/Doc", "https://docs.feishu.cn/docx/Doc?from=new&id=1", "https://docs.feishu.cn/docx/Doc"},
		{"https://docs.feishu.cn/docx/Doc", "https://docs.feishu.cn/wiki/Alias?from=old", "https://docs.feishu.cn/docx/Doc"},
	}
	revisions := []string{"", "r1", "rev:01", "r2", "sha-one", "sha-two"}
	digests := []string{"", "digest-a", "digest-b"}
	randomBatch := func() json.RawMessage {
		batch := make(map[string]any)
		for index := range 1 + random.IntN(3) {
			source := sources[random.IntN(len(sources))]
			receipt := personalTodoMaterialReceipt{
				URL: source[random.IntN(2)], CanonicalRef: source[random.IntN(len(source))],
				ReadRevision: revisions[random.IntN(len(revisions))], DigestID: digests[random.IntN(len(digests))],
			}
			if random.IntN(3) != 0 {
				receipt.VerifiedAt = new(time.Unix(int64(random.IntN(3)), 0).UTC())
			}
			mapKey := fmt.Sprintf("receipt-%d", index)
			if random.IntN(4) == 0 {
				mapKey = receipt.CanonicalRef
				receipt.CanonicalRef = ""
			}
			entry := struct {
				personalTodoMaterialReceipt
				Note string `json:"extra"`
			}{receipt, digests[random.IntN(len(digests))]}
			if random.IntN(4) == 0 {
				raw, err := json.Marshal(entry)
				if err != nil {
					t.Fatal(err)
				}
				batch[mapKey] = json.RawMessage(bytes.ReplaceAll(raw, []byte(`"digest_id":`), []byte(`"DIGEST_ID":`)))
			} else {
				batch[mapKey] = entry
			}
		}
		out, err := json.Marshal(batch)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	merge := func(left, right json.RawMessage) json.RawMessage {
		t.Helper()
		result, err := mergePersonalTodoMaterialReceipts(left, right)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for trial := range trials {
		first, second, third := randomBatch(), randomBatch(), randomBatch()
		arbitrary := make([]byte, random.IntN(48))
		component := make([]byte, len(arbitrary))
		const queryBytes = "abZ012%&=+; :/?#[]%zF\t\n\u00a0"
		for index := range arbitrary {
			arbitrary[index] = byte(random.IntN(256))
			component[index] = queryBytes[random.IntN(len(queryBytes))]
		}
		for _, ref := range append(sources[random.IntN(len(sources))][:], string(arbitrary), "HTTPS://H/p?"+string(component)+"&from=x") {
			once := NormalizePersonalTodoMaterialRef(ref)
			if twice := NormalizePersonalTodoMaterialRef(once); once != twice {
				t.Fatalf("trial %d: normalize(%q) = %q, second pass = %q", trial, ref, once, twice)
			}
		}
		normalized, err := NormalizePersonalTodoMaterialReceipts(first)
		if err != nil {
			t.Fatal(err)
		}
		pair := merge(first, second)
		for _, check := range []struct {
			law       string
			got, want json.RawMessage
		}{
			{"commutativity", merge(second, first), pair},
			{"associativity", merge(first, merge(second, third)), merge(pair, third)},
			{"idempotence", merge(first, first), normalized},
			{"normalization before merge", merge(normalized, second), pair},
		} {
			if !bytes.Equal(check.got, check.want) {
				t.Fatalf("trial %d: %s failed for %s, %s, %s: got %s, want %s",
					trial, check.law, first, second, third, check.got, check.want)
			}
		}
	}
	t.Logf("%d random receipt triples, 0 violations across 4 merge laws and URL normalization idempotence", trials)
}

func TestPersonalTodoMaterialQueryUpsertFencesLegacyDigest(t *testing.T) {
	for _, test := range []struct{ base, query, legacy string }{
		{"https://www.youtube.com/watch", "v", "https://www.youtube.com/watch"},
		{"https://news.ycombinator.com/item", "id", "https://news.ycombinator.com/item"},
		{"https://github.com/acme/example/pull/7/files", "commit_id", "https://github.com/acme/example/pull/7"},
		{"https://h/p%2F", "escaped_slash", "https://h/p"},
		{"https://github.com:8443/acme/example/pull/7/files", "port_view", "https://github.com/acme/example/pull/7"},
		{"https://gitlab.com/group/app/-/merge_requests/7/diffs", "gitlab_commit",
			"https://gitlab.com/group/app/-/merge_requests/7/diffs?gitlab_commit=2"},
	} {
		t.Run(test.query, func(t *testing.T) {
			d := open(t)
			ctx := t.Context()
			now := time.Now().UTC()
			row := TodoRow{ID: "receipt-source", Title: "Review", CreatedAt: now, UpdatedAt: now}
			if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{}); err != nil {
				t.Fatal(err)
			}
			first := test.base + "?" + test.query + "=1"
			second := test.base + "?" + test.query + "=2"
			legacy, err := json.Marshal(map[string]personalTodoMaterialReceipt{test.legacy: {
				URL: first + "&from=old", CanonicalRef: test.legacy, ReadRevision: "r1", DigestID: "first",
			}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.pool.Exec(ctx, `UPDATE pt_items SET material_receipts = $2 WHERE todo_id = $1`, row.ID, string(legacy)); err != nil {
				t.Fatal(err)
			}
			update := func(ref, digest string) {
				t.Helper()
				raw, err := json.Marshal(map[string]personalTodoMaterialReceipt{ref: {
					URL: ref, CanonicalRef: NormalizePersonalTodoMaterialRef(ref), ReadRevision: "r1", DigestID: digest,
				}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err := d.EditTodo(ctx, row.ID, TodoEdit{
					PersonalFields: &PersonalTodoFieldsEdit{MaterialReceipts: raw},
				}, now.Add(time.Minute)); err != nil {
					t.Fatal(err)
				}
			}
			assertDigests := func(firstDigest, secondDigest string) {
				t.Helper()
				details, err := d.PersonalTodoDetails(ctx, []string{row.ID})
				if err != nil {
					t.Fatal(err)
				}
				normalized, err := NormalizePersonalTodoMaterialReceipts(details[row.ID].MaterialReceipts)
				if err != nil {
					t.Fatal(err)
				}
				var receipts map[string]personalTodoMaterialReceipt
				if err := json.Unmarshal(normalized, &receipts); err != nil {
					t.Fatal(err)
				}
				if len(receipts) != 2 || receipts[first].DigestID != firstDigest || receipts[second].DigestID != secondDigest ||
					receipts[first].URL != first+"&from=old" || receipts[second].ReadRevision != "r1" {
					t.Fatalf("digests crossed query identities: %s", normalized)
				}
			}
			update(second, "")
			assertDigests("", "")
			update(second+"&utm_campaign=test", "second")
			assertDigests("", "second")
			update(first+"&from=old", "first-reverified")
			assertDigests("first-reverified", "second")
		})
	}
}

func TestPersonalTodoMaterialLegacyRekeyDropsAmbiguousDigest(t *testing.T) {
	const base = "https://www.youtube.com/watch"
	const oldURL, newURL = base + "?v=A", base + "?v=B"
	for _, test := range []struct {
		name, ref, wantDigest string
		aliases               []string
	}{
		{"no aliases left after collision", base, "", nil},
		{"only same-source aliases left", base, "", []string{"", newURL + "&utm_medium=chat"}},
		{"different query", base, "", []string{oldURL, newURL + "&from=old"}},
		{"old map key only", "", "", nil},
		{"previously stripped alias", base, "", []string{base}},
		{"already bound to the exact key", newURL, "digest-a", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			verified := time.Unix(100, 0).UTC()
			raw, err := json.Marshal(map[string]personalTodoMaterialReceipt{base: {
				URL: newURL, CanonicalRef: test.ref, ReadRevision: "r1", DigestID: "digest-a", URLAliases: test.aliases,
				VerifiedAt: &verified,
			}})
			if err != nil {
				t.Fatal(err)
			}
			digest := func(receipts json.RawMessage, key string) string {
				t.Helper()
				var stored map[string]personalTodoMaterialReceipt
				if err := json.Unmarshal(receipts, &stored); err != nil {
					t.Fatal(err)
				}
				if len(stored) != 1 || stored[key].CanonicalRef != key || stored[key].URL != newURL ||
					stored[key].ReadRevision != "r1" || stored[key].VerifiedAt == nil || !stored[key].VerifiedAt.Equal(verified) {
					t.Fatalf("receipt was not keyed to %q: %s", key, receipts)
				}
				return stored[key].DigestID
			}
			normalized, err := NormalizePersonalTodoMaterialReceipts(raw)
			if err != nil {
				t.Fatal(err)
			}
			if got := digest(normalized, newURL); got != test.wantDigest {
				t.Fatalf("legacy rekey digest = %q, want %q: %s", got, test.wantDigest, normalized)
			}
			again, err := NormalizePersonalTodoMaterialReceipts(normalized)
			if err != nil || !bytes.Equal(again, normalized) {
				t.Fatalf("rekey normalization was not idempotent: %s, %v", again, err)
			}
			if test.wantDigest == "" {
				fresh, err := json.Marshal(map[string]personalTodoMaterialReceipt{newURL: {
					URL: newURL, CanonicalRef: newURL, ReadRevision: "r1", DigestID: "digest-z", VerifiedAt: &verified,
				}})
				if err != nil {
					t.Fatal(err)
				}
				merged, err := mergePersonalTodoMaterialReceipts(normalized, fresh)
				if err != nil {
					t.Fatal(err)
				}
				if got := digest(merged, newURL); got != "digest-z" {
					t.Fatalf("fresh digest lost after migration: %s", merged)
				}
			}
		})
	}
}

func TestPersonalTodoMaterialHistoricalRekeysFenceDigests(t *testing.T) {
	for _, test := range []struct{ name, oldKey, source, want string }{
		{"encoded slash", "https://h/p", "https://h/p%2F?v=B", "https://h/p%2F?v=B"},
		{"encoded slashes and default HTTPS port", "https://h:443/p", "HTTPS://H:443/p%2f%2F/?v=B", "https://h/p%2f%2F?v=B"},
		{"default HTTP port and key spelling", "http://h/p", "HTTP://H:80/p%2F?v=B", "http://h/p%2F?v=B"},
		{"encoded slash without query", "https://h/p", "https://h/p%2F", "https://h/p%2F"},
		{"GitHub default port", "https://github.com/acme/example/pull/7", "https://github.com:443/acme/example/pull/7/files?commit_id=B", "https://github.com/acme/example/pull/7/files?commit_id=B"},
		{"historically portless GitHub root", "https://github.com/acme/example/pull/7", "https://github.com:8443/acme/example/pull/7/files?commit_id=B", "https://github.com:8443/acme/example/pull/7/files?commit_id=B"},
		{"GitLab TaskLink root", "https://gitlab.com/group/sub/app/-/merge_requests/42", "https://gitlab.com/Group/Sub/App/merge_requests/42/diffs?tab=changes", "https://gitlab.com/Group/Sub/App/merge_requests/42/diffs?tab=changes"},
		{"generic TaskLink root", "https://codeberg.org/owner/repo/pulls/12", "https://codeberg.org/Owner/Repo/pulls/12/files?commit_id=B", "https://codeberg.org/Owner/Repo/pulls/12/files?commit_id=B"},
		{"other historical map key", "opaque:old-source", "https://h/p?v=B", "https://h/p?v=B"},
	} {
		t.Run(test.name, func(t *testing.T) {
			canonicalRefs := []string{""}
			if test.oldKey != "opaque:old-source" {
				canonicalRefs = append(canonicalRefs, test.oldKey)
			}
			for _, canonical := range canonicalRefs {
				entry := personalTodoMaterialReceipt{URL: test.source, CanonicalRef: canonical, ReadRevision: "r1", DigestID: "digest-a"}
				raw, err := json.Marshal(map[string]personalTodoMaterialReceipt{test.oldKey: entry})
				if err != nil {
					t.Fatal(err)
				}
				normalized, err := NormalizePersonalTodoMaterialReceipts(raw)
				if err != nil {
					t.Fatal(err)
				}
				var got map[string]personalTodoMaterialReceipt
				if err := json.Unmarshal(normalized, &got); err != nil {
					t.Fatal(err)
				}
				if len(got) != 1 || got[test.want].CanonicalRef != test.want || got[test.want].URL != test.source ||
					got[test.want].ReadRevision != "r1" || got[test.want].DigestID != "" {
					t.Errorf("old map key %q, canonical_ref %q: rekey did not fence the old digest: %s", test.oldKey, canonical, normalized)
					continue
				}
				entry.CanonicalRef, entry.DigestID = test.want, "digest-b"
				fresh, err := json.Marshal(map[string]personalTodoMaterialReceipt{test.want: entry})
				if err != nil {
					t.Fatal(err)
				}
				merged, err := mergePersonalTodoMaterialReceipts(normalized, fresh)
				if err != nil {
					t.Fatal(err)
				}
				fresh, err = NormalizePersonalTodoMaterialReceipts(fresh)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(merged, fresh) {
					t.Fatalf("fresh evidence for %q was lost: %s", test.want, merged)
				}
			}
		})
	}
}

func TestPersonalTodoMaterialMixedCaseDigestStaysFenced(t *testing.T) {
	for _, test := range []struct {
		name, raw, want string
	}{
		{"reported input", `{"https://h/p":{"url":"https://h/p%2F?v=B","read_revision":"r1","DIGEST_ID":"digest-a"}}`,
			`{"https://h/p%2F?v=B":{"canonical_ref":"https://h/p%2F?v=B","read_revision":"r1","url":"https://h/p%2F?v=B"}}`},
		{"all known field variants and an extension", `{"https://h/p":{"URL":"https://h/p%2F?v=B","Canonical_Ref":"https://h/p","READ_REVISION":"r1",
			"DiGeSt_Id":"digest-a","Verified_At":"2026-12-11T13:01:00Z","URL_Aliases":["https://h/other"],"EXTRA":{"KeY":"value"}}}`,
			`{"https://h/p%2F?v=B":{"EXTRA":{"KeY":"value"},"canonical_ref":"https://h/p%2F?v=B","read_revision":"r1","url":"https://h/p%2F?v=B","url_aliases":["https://h/other"],"verified_at":"2026-12-11T13:01:00Z"}}`},
		{"digest already bound to the target", `{"https://h/p%2F?v=B":{"url":"https://h/p%2F?v=B","canonical_ref":"https://h/p%2F?v=B","DIGEST_ID":"digest-b"}}`,
			`{"https://h/p%2F?v=B":{"canonical_ref":"https://h/p%2F?v=B","digest_id":"digest-b","url":"https://h/p%2F?v=B"}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			first, err := NormalizePersonalTodoMaterialReceipts(json.RawMessage(test.raw))
			if err != nil {
				t.Fatal(err)
			}
			second, err := NormalizePersonalTodoMaterialReceipts(first)
			if err != nil || string(first) != test.want || string(second) != test.want {
				t.Fatalf("first=%s second=%s err=%v; both passes must produce %s", first, second, err, test.want)
			}
		})
	}
}

func TestPersonalTodoMaterialTaskLinkViewRekeysFenceDigests(t *testing.T) {
	for _, test := range []struct {
		name, explicit, link, want, digest string
	}{
		{"GitLab sibling view", "https://gitlab.com/group/app/-/merge_requests/7/diffs?commit_id=A", "https://gitlab.com/group/app/-/merge_requests/7/diffs?commit_id=B",
			"https://gitlab.com/group/app/-/merge_requests/7/diffs?commit_id=B", ""},
		{"self-hosted legacy portless root", "https://forge.example/acme/app/pulls/7", "https://forge.example:8443/acme/app/pulls/7/files?commit_id=B",
			"https://forge.example:8443/acme/app/pulls/7/files?commit_id=B", ""},
		{"different forge instance", "https://forge.example:9443/acme/app/pulls/7/files?commit_id=A", "https://forge.example:8443/acme/app/pulls/7/files?commit_id=B",
			"https://forge.example:9443/acme/app/pulls/7/files?commit_id=A", "digest-a"},
		{"Feishu alias", "https://docs.feishu.cn/docx/Doc", "https://docs.feishu.cn/wiki/Alias?from=chat",
			"https://docs.feishu.cn/docx/Doc", "digest-a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]personalTodoMaterialReceipt{test.explicit: {
				URL: test.link, CanonicalRef: test.explicit, ReadRevision: "r1", DigestID: "digest-a",
			}})
			if err != nil {
				t.Fatal(err)
			}
			normalized, err := NormalizePersonalTodoMaterialReceipts(raw)
			if err != nil {
				t.Fatal(err)
			}
			var receipts map[string]personalTodoMaterialReceipt
			if err := json.Unmarshal(normalized, &receipts); err != nil {
				t.Fatal(err)
			}
			if got := receipts[test.want]; len(receipts) != 1 || got.CanonicalRef != test.want || got.URL != test.link || got.DigestID != test.digest {
				t.Fatalf("want key %q with digest %q: %s", test.want, test.digest, normalized)
			}
		})
	}
}

func TestPersonalTodoMaterialReceiptsUpsertKeepsFreshestEvidence(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	row := TodoRow{ID: "receipt-source", Title: "Review", Notes: "https://docs.feishu.cn/docx/Doc", CreatedAt: now, UpdatedAt: now}
	const first = `{"https://docs.feishu.cn/docx/Doc":{"url":"https://docs.feishu.cn/docx/Doc?from=new",
		"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r2","digest_id":"digest-2",
		"verified_at":"2026-12-11T13:01:00Z"}}`
	if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{MaterialReceipts: json.RawMessage(first)}); err != nil {
		t.Fatal(err)
	}
	const late = `{"https://docs.feishu.cn/docx/Doc":{"url":"https://docs.feishu.cn/docx/Doc?from=old",
		"canonical_ref":"https://docs.feishu.cn/docx/Doc","read_revision":"r1","digest_id":"digest-1",
		"verified_at":"2026-12-11T04:00:00Z"},
		"https://docs.larksuite.com/wiki/New":{"url":"https://docs.larksuite.com/wiki/New",
			"canonical_ref":"https://docs.larksuite.com/wiki/New"}}`
	if _, err := d.EditTodo(ctx, row.ID, TodoEdit{
		PersonalFields: &PersonalTodoFieldsEdit{MaterialReceipts: json.RawMessage(late)},
	}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	details, err := d.PersonalTodoDetails(ctx, []string{row.ID})
	if err != nil || len(details) != 1 {
		t.Fatalf("personal details = %v, err = %v", details, err)
	}
	var receipts map[string]personalTodoMaterialReceipt
	if err := json.Unmarshal(details[row.ID].MaterialReceipts, &receipts); err != nil {
		t.Fatal(err)
	}
	doc := receipts["https://docs.feishu.cn/docx/Doc"]
	if doc.ReadRevision != "r2" || doc.DigestID != "digest-2" || doc.URL != "https://docs.feishu.cn/docx/Doc?from=new" {
		t.Fatalf("late receipt regressed stored evidence: %+v", doc)
	}
	if _, ok := receipts["https://docs.larksuite.com/wiki/New"]; !ok {
		t.Fatalf("late receipt did not add its new source: %+v", receipts)
	}
}

func TestPersonalTodoMaterialReceiptsDatabaseShape(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	row := TodoRow{ID: "receipt-shape", Title: "Legacy write", CreatedAt: now, UpdatedAt: now}
	if err := d.CreateTodo(ctx, row); err != nil {
		t.Fatal(err)
	}
	var receipt json.RawMessage
	if err := d.pool.QueryRow(ctx, `INSERT INTO pt_items (todo_id) VALUES ($1) RETURNING material_receipts`, row.ID).Scan(&receipt); err != nil {
		t.Fatal(err)
	}
	if string(receipt) != "{}" {
		t.Fatalf("legacy writer default receipts = %s", receipt)
	}
	_, err := d.pool.Exec(ctx, `UPDATE pt_items SET material_receipts = '[]'::jsonb WHERE todo_id = $1`, row.ID)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != "23514" || pgError.ConstraintName != "pt_items_material_receipts_object" {
		t.Fatalf("database accepted an invalid receipt shape or failed for another reason: %v", err)
	}
}

func TestPersonalTodoMaterialReceiptsUpsertSerializesConcurrentEdits(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC()
	row := TodoRow{ID: "concurrent-receipts", Title: "Concurrent", CreatedAt: now, UpdatedAt: now}
	if err := d.CreatePersonalTodo(ctx, row, PersonalTodoFieldsEdit{}); err != nil {
		t.Fatal(err)
	}
	const count = 8
	start := make(chan struct{})
	errs := make(chan error, count)
	for i := range count {
		go func() {
			<-start
			receipt := fmt.Sprintf(`{"https://docs.feishu.cn/docx/Doc%d":{"url":"https://docs.feishu.cn/docx/Doc%d",
				"canonical_ref":"https://docs.feishu.cn/docx/Doc%d"}}`, i, i, i)
			_, err := d.EditTodo(ctx, row.ID, TodoEdit{
				PersonalFields: &PersonalTodoFieldsEdit{MaterialReceipts: json.RawMessage(receipt)},
			}, now.Add(time.Duration(i+1)*time.Minute))
			errs <- err
		}()
	}
	close(start)
	for range count {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	details, err := d.PersonalTodoDetails(ctx, []string{row.ID})
	if err != nil || len(details) != 1 {
		t.Fatalf("personal details = %v, err = %v", details, err)
	}
	var receipts map[string]personalTodoMaterialReceipt
	if err := json.Unmarshal(details[row.ID].MaterialReceipts, &receipts); err != nil {
		t.Fatal(err)
	}
	if len(receipts) != count {
		t.Fatalf("concurrent edits lost receipts: got %d, want %d (%+v)", len(receipts), count, receipts)
	}
}
