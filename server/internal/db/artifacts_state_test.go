package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

// stateTestPage publishes a one-file page for owner under issuer and returns it. It also returns a publish helper for
// a new version of the same page.
func stateTestPage(t *testing.T, d *DB, issuer, owner string, now time.Time) PublishedArtifact {
	t.Helper()
	ctx := context.Background()
	sha := strings.Repeat("a", 64)
	if err := d.UpsertArtifactBlob(ctx, sha, 10, now); err != nil {
		t.Fatalf("UpsertArtifactBlob: %v", err)
	}
	art, _ := stateTestPublish(t, d, issuer, owner, "", sha, now)
	return art
}

func stateTestPublish(t *testing.T, d *DB, issuer, owner, target, sha string, now time.Time) (PublishedArtifact, PublishedArtifactDraft) {
	t.Helper()
	ctx := context.Background()
	manifest := []byte(`[{"path":"index.html","sha256":"` + sha + `","size_bytes":10,"content_type":"text/html; charset=utf-8"}]`)
	draft, err := d.CreateArtifactDraft(ctx, ArtifactDraftInput{
		DraftID: artifactRandID("drf_"), Issuer: issuer, OwnerSubject: owner,
		SourceKind: "owner_upload", TargetArtifactID: target, Title: "Tracker", NetworkLevel: "standard",
		EntryPath: "index.html", ManifestJSON: manifest, ContentSHA256: "digest-" + artifactRandID(""),
		TotalBytes: 10, FileCount: 1, WarningsJSON: []byte(`[]`), SuggestedExpiryDays: 7,
		ExpiresAt: now.Add(time.Hour), Now: now,
	}, 20)
	if err != nil {
		t.Fatalf("CreateArtifactDraft: %v", err)
	}
	art, err := d.PublishArtifactDraft(ctx, ArtifactPublishInput{
		DraftID: draft.DraftID, Issuer: issuer, OwnerSubject: owner, ExpectedRevision: draft.Revision,
		ContentSHA256: draft.ContentSHA256, TokenHash: artifactRandID("th_"), TokenSealed: "sealed",
		MaxActivePerUser: 100, MaxVersions: 20, Now: now,
	})
	if err != nil {
		t.Fatalf("PublishArtifactDraft: %v", err)
	}
	return art, draft
}

func stateValue(s string) json.RawMessage { return json.RawMessage(s) }

func revPtr(n int64) *int64 { return &n }

func stateTestLimits() ArtifactStateLimits {
	return ArtifactStateLimits{MaxValueBytes: 256 << 10, MaxPageBytes: 10 << 20, MaxPageKeys: 5000, MaxOwnerBytes: 100 << 20, MaxHubBytes: 1 << 30}
}

func TestArtifactStateKeysAndValues(t *testing.T) {
	for _, k := range []string{"a", "todos", "user:1/list.v2", "A-Z_0.9", strings.Repeat("k", 128)} {
		if !ValidArtifactStateKey(k) {
			t.Errorf("ValidArtifactStateKey(%q) = false", k)
		}
	}
	for _, k := range []string{"", "a..b", "..", "a b", "a?b", "é", "a%b", "a\\b", strings.Repeat("k", 129)} {
		if ValidArtifactStateKey(k) {
			t.Errorf("ValidArtifactStateKey(%q) = true", k)
		}
	}
	if !ValidArtifactStatePrefix("") || ValidArtifactStatePrefix("a..") {
		t.Fatal("prefix validation")
	}
	for raw, want := range map[string]string{`{ "b" : [1, 2], "a": 0 }`: `{"b":[1,2],"a":0}`, ` "x" `: `"x"`, `null`: `null`, `12.5`: `12.5`} {
		got, err := NormalizeArtifactStateValue(json.RawMessage(raw))
		if err != nil || string(got) != want {
			t.Errorf("NormalizeArtifactStateValue(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{``, `{`, `{"a":1} {"b":2}`, `undefined`} {
		if _, err := NormalizeArtifactStateValue(json.RawMessage(raw)); !errors.Is(err, ErrArtifactStateInvalidValue) {
			t.Errorf("NormalizeArtifactStateValue(%q) = %v, want ErrArtifactStateInvalidValue", raw, err)
		}
	}
}

func TestArtifactStateCRUDAndIfMatch(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	issuer := "hub-" + artifactRandID("")
	art := stateTestPage(t, d, issuer, "owner-a", now)
	id := art.ArtifactID
	lim := stateTestLimits()

	set := func(scope, key, value string, ifMatch *int64, by string) (ArtifactStateItem, error) {
		return d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: scope, Key: key, Value: stateValue(value), IfMatch: ifMatch, By: by, Limits: lim, Now: now})
	}

	// Create only if absent (If-Match 0).
	// Object key order survives the round trip.
	it, err := set(ArtifactStateMine, "todos", `[ {"t":"milk", "b": 1, "a": 2} ]`, revPtr(0), ArtifactStateByOwnerPage)
	if err != nil || it.Revision != 1 || string(it.Value) != `[{"t":"milk","b":1,"a":2}]` || it.Bytes != len(it.Value) || it.UpdatedBy != ArtifactStateByOwnerPage {
		t.Fatalf("create = %+v (value %s), %v", it, it.Value, err)
	}
	var ce *ArtifactStateConflictError
	if _, err := set(ArtifactStateMine, "todos", `1`, revPtr(0), ArtifactStateByOwnerPage); !errors.Is(err, ErrArtifactStateConflict) || !errors.As(err, &ce) || ce.Current == nil || ce.Current.Revision != 1 {
		t.Fatalf("second create = %v (%+v), want conflict carrying rev 1", err, ce)
	}
	// Matching revision, then a stale one that returns the latest value.
	it, err = set(ArtifactStateMine, "todos", `["milk","eggs"]`, revPtr(1), ArtifactStateByAssistant)
	if err != nil || it.Revision != 2 || it.UpdatedBy != ArtifactStateByAssistant {
		t.Fatalf("matching write = %+v, %v", it, err)
	}
	if _, err := set(ArtifactStateMine, "todos", `[]`, revPtr(1), ArtifactStateByOwnerPage); !errors.As(err, &ce) || ce.Current == nil || ce.Current.Revision != 2 || !strings.Contains(string(ce.Current.Value), "eggs") {
		t.Fatalf("stale write = %v, want conflict with latest value", err)
	}
	if _, err := set(ArtifactStateMine, "missing", `1`, revPtr(4), ArtifactStateByOwnerPage); !errors.As(err, &ce) || ce.Current != nil {
		t.Fatalf("If-Match on a missing key = %v, want conflict with no current item", err)
	}
	// Unconditional write; the scopes are separate.
	if _, err := set(ArtifactStatePublicRead, "todos", `"public"`, nil, ArtifactStateByOwnerPage); err != nil {
		t.Fatal(err)
	}
	got, ok, err := d.GetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, "todos")
	if err != nil || !ok || got.Revision != 2 || !strings.Contains(string(got.Value), "eggs") {
		t.Fatalf("get mine = %+v %v %v", got, ok, err)
	}
	if _, ok, err := d.GetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, "nope"); ok || err != nil {
		t.Fatalf("get missing = %v %v", ok, err)
	}
	many, err := d.GetArtifactStateMany(ctx, issuer, "owner-a", id, ArtifactStatePublicRead, []string{"todos", "nope"})
	if err != nil || len(many) != 1 || string(many["todos"].Value) != `"public"` {
		t.Fatalf("get many = %+v %v", many, err)
	}

	// Another owner, an unknown page and bad input.
	if _, _, err := d.GetArtifactState(ctx, issuer, "owner-b", id, ArtifactStateMine, "todos"); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("other owner read = %v", err)
	}
	if _, err := d.SetArtifactState(ctx, issuer, "owner-b", id, ArtifactStateWrite{Scope: ArtifactStateMine, Key: "x", Value: stateValue(`1`), By: ArtifactStateByOwnerPage}); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("other owner write = %v", err)
	}
	if _, err := set("shared", "x", `1`, nil, ArtifactStateByOwnerPage); !errors.Is(err, ErrArtifactStateInvalidScope) {
		t.Fatalf("bad scope = %v", err)
	}
	if _, err := set(ArtifactStateMine, "../x", `1`, nil, ArtifactStateByOwnerPage); !errors.Is(err, ErrArtifactStateInvalidKey) {
		t.Fatalf("bad key = %v", err)
	}
	if _, err := set(ArtifactStateMine, "x", `{`, nil, ArtifactStateByOwnerPage); !errors.Is(err, ErrArtifactStateInvalidValue) {
		t.Fatalf("bad value = %v", err)
	}

	// Delete with If-Match, the usage follows.
	if _, err := d.DeleteArtifactState(ctx, issuer, "owner-a", id, ArtifactStateDelete{Scope: ArtifactStateMine, Key: "todos", IfMatch: revPtr(1), By: ArtifactStateByOwnerPage}); !errors.As(err, &ce) || ce.Current.Revision != 2 {
		t.Fatalf("stale delete = %v", err)
	}
	if deleted, err := d.DeleteArtifactState(ctx, issuer, "owner-a", id, ArtifactStateDelete{Scope: ArtifactStateMine, Key: "todos", IfMatch: revPtr(2), By: ArtifactStateByOwnerPage}); !deleted || err != nil {
		t.Fatalf("delete = %v %v", deleted, err)
	}
	if deleted, err := d.DeleteArtifactState(ctx, issuer, "owner-a", id, ArtifactStateDelete{Scope: ArtifactStateMine, Key: "todos", IfMatch: revPtr(0), By: ArtifactStateByOwnerPage}); deleted || err != nil {
		t.Fatalf("delete absent with If-Match 0 = %v %v", deleted, err)
	}
	u, err := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id)
	if err != nil || u.MineKeys != 0 || u.MineBytes != 0 || u.PublicReadKeys != 1 || u.PublicReadBytes != int64(len(`"public"`)) {
		t.Fatalf("usage = %+v %v", u, err)
	}
	// A recreated key starts again at revision 1.
	if it, err := set(ArtifactStateMine, "todos", `1`, revPtr(0), ArtifactStateByOwnerPage); err != nil || it.Revision != 1 {
		t.Fatalf("recreate = %+v %v", it, err)
	}
}

func TestArtifactStateListExportAndClear(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	issuer := "hub-" + artifactRandID("")
	id := stateTestPage(t, d, issuer, "owner-a", now).ArtifactID
	keys := []string{"a_1", "a_2", "aa", "ab", "b/1", "b/2", "b/3", "c"}
	for i, k := range keys {
		if _, err := d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStateMine, Key: k, Value: stateValue(fmt.Sprintf(`"%s-%d"`, strings.Repeat("v", 10), i)), By: ArtifactStateByOwnerPage}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStatePublicRead, Key: "notice", Value: stateValue(`"hi"`), By: ArtifactStateByOwnerPage}); err != nil {
		t.Fatal(err)
	}

	var all []string
	cursor := ""
	for range 10 {
		page, err := d.ListArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, ArtifactStateListOptions{Limit: 3, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range page.Items {
			if it.Value != nil {
				t.Fatalf("listing without values returned %s", it.Value)
			}
			all = append(all, it.Key)
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	if strings.Join(all, ",") != strings.Join(keys, ",") {
		t.Fatalf("paged keys = %v, want %v", all, keys)
	}
	// "_" in a prefix is literal, not a LIKE wildcard.
	page, err := d.ListArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, ArtifactStateListOptions{Prefix: "a_"})
	if err != nil || len(page.Items) != 2 || page.Items[0].Key != "a_1" || page.NextCursor != "" {
		t.Fatalf("prefix a_ = %+v %v", page, err)
	}
	page, err = d.ListArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, ArtifactStateListOptions{Prefix: "b/", IncludeValues: true, MaxValueBytes: 30})
	if err != nil || len(page.Items) != 2 || page.NextCursor != "b/2" || page.Items[0].Value == nil {
		t.Fatalf("value-bounded page = %+v %v", page, err)
	}
	page, err = d.ListArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, ArtifactStateListOptions{Prefix: "b/", IncludeValues: true, MaxValueBytes: 1})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("a page always holds one item: %+v %v", page, err)
	}

	exported, err := d.ExportArtifactState(ctx, issuer, "owner-a", id, "")
	if err != nil || len(exported) != len(keys)+1 || exported[0].Scope != ArtifactStateMine || exported[len(exported)-1].Key != "notice" {
		t.Fatalf("export = %d items %v", len(exported), err)
	}
	if only, _ := d.ExportArtifactState(ctx, issuer, "owner-a", id, ArtifactStatePublicRead); len(only) != 1 {
		t.Fatalf("export public = %d", len(only))
	}
	usages, err := d.ArtifactStateUsagesForOwner(ctx, issuer, "owner-a")
	if err != nil || usages[id].Keys() != len(keys)+1 {
		t.Fatalf("usages = %+v %v", usages, err)
	}

	n, err := d.ClearArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, now)
	if err != nil || n != len(keys) {
		t.Fatalf("clear mine = %d %v", n, err)
	}
	u, _ := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id)
	if u.MineKeys != 0 || u.MineBytes != 0 || u.PublicReadKeys != 1 {
		t.Fatalf("usage after clear = %+v", u)
	}
	if _, err := d.ClearArtifactState(ctx, issuer, "owner-b", id, "", now); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("other owner clear = %v", err)
	}
}

func TestArtifactStateQuotasAndLock(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	issuer := "hub-" + artifactRandID("")
	p1 := stateTestPage(t, d, issuer, "owner-a", now).ArtifactID
	p2 := stateTestPage(t, d, issuer, "owner-a", now).ArtifactID
	other := stateTestPage(t, d, issuer, "owner-b", now).ArtifactID
	write := func(owner, id, key string, size int, lim ArtifactStateLimits) error {
		_, err := d.SetArtifactState(ctx, issuer, owner, id, ArtifactStateWrite{Scope: ArtifactStateMine, Key: key, Value: stateValue(`"` + strings.Repeat("x", size-2) + `"`), By: ArtifactStateByOwnerPage, Limits: lim})
		return err
	}

	if err := write("owner-a", p1, "big", 101, ArtifactStateLimits{MaxValueBytes: 100}); !errors.Is(err, ErrArtifactStateValueTooLarge) {
		t.Fatalf("value limit = %v", err)
	}
	if err := write("owner-a", p1, "fits", 100, ArtifactStateLimits{MaxValueBytes: 100}); err != nil {
		t.Fatalf("value at the limit = %v", err)
	}
	// Page bytes and keys.
	page := ArtifactStateLimits{MaxPageBytes: 250, MaxPageKeys: 3}
	if err := write("owner-a", p1, "b", 150, page); err != nil {
		t.Fatal(err)
	}
	if err := write("owner-a", p1, "c", 3, page); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		// 100 + 150 already stored: any growth passes the page's 250 bytes.
		t.Fatalf("page bytes limit = %v", err)
	}
	if err := write("owner-a", p1, "b", 140, page); err != nil {
		t.Fatalf("shrinking a value under a full page = %v", err)
	}
	if err := write("owner-a", p1, "c", 10, page); err != nil {
		t.Fatalf("a key within the page limits = %v", err)
	}
	if err := write("owner-a", p1, "d", 3, ArtifactStateLimits{MaxPageKeys: 3}); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("page keys limit = %v", err)
	}
	// Owner total spans pages; hub total spans owners. p1 holds 100+140+10 = 250 bytes.
	if err := write("owner-a", p2, "x", 60, ArtifactStateLimits{MaxOwnerBytes: 300}); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("owner limit = %v", err)
	}
	if err := write("owner-a", p2, "x", 50, ArtifactStateLimits{MaxOwnerBytes: 300}); err != nil {
		t.Fatalf("owner limit boundary = %v", err)
	}
	if err := write("owner-b", other, "y", 50, ArtifactStateLimits{MaxOwnerBytes: 300}); err != nil {
		t.Fatalf("another owner has its own total: %v", err)
	}
	if err := write("owner-b", other, "z", 3, ArtifactStateLimits{MaxHubBytes: 350}); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("hub limit = %v", err)
	}
	ownerBytes, hubBytes, err := d.ArtifactStateTotals(ctx, issuer, "owner-a")
	if err != nil || ownerBytes != 300 || hubBytes != 350 {
		t.Fatalf("totals = %d %d %v", ownerBytes, hubBytes, err)
	}
	if b, k, err := d.ArtifactStateHubTotals(ctx); err != nil || b != 350 || k != 5 {
		t.Fatalf("hub totals = %d %d %v", b, k, err)
	}

	// The read-only lock refuses page and assistant writes; the owner's app may still delete.
	locked := true
	cur, _ := d.GetArtifactForOwner(ctx, issuer, "owner-a", p1)
	upd, err := d.UpdateArtifactForOwner(ctx, issuer, "owner-a", p1, ArtifactUpdatePatch{ExpectedRevision: cur.Revision, OwnerStateLocked: &locked})
	if err != nil || !upd.OwnerStateLocked {
		t.Fatalf("lock = %+v %v", upd.OwnerStateLocked, err)
	}
	if err := write("owner-a", p1, "b", 5, ArtifactStateLimits{}); !errors.Is(err, ErrArtifactStateLocked) {
		t.Fatalf("page write while locked = %v", err)
	}
	if _, err := d.SetArtifactState(ctx, issuer, "owner-a", p1, ArtifactStateWrite{Scope: ArtifactStateMine, Key: "b", Value: stateValue(`1`), By: ArtifactStateByAssistant}); !errors.Is(err, ErrArtifactStateLocked) {
		t.Fatalf("assistant write while locked = %v", err)
	}
	if _, err := d.DeleteArtifactState(ctx, issuer, "owner-a", p1, ArtifactStateDelete{Scope: ArtifactStateMine, Key: "b", By: ArtifactStateByOwnerPage}); !errors.Is(err, ErrArtifactStateLocked) {
		t.Fatalf("page delete while locked = %v", err)
	}
	if deleted, err := d.DeleteArtifactState(ctx, issuer, "owner-a", p1, ArtifactStateDelete{Scope: ArtifactStateMine, Key: "b", By: ArtifactStateByOwnerApp}); !deleted || err != nil {
		t.Fatalf("app delete while locked = %v %v", deleted, err)
	}
	// Reading is unaffected, and the admin listing carries per-page totals only.
	if _, ok, err := d.GetArtifactState(ctx, issuer, "owner-a", p1, ArtifactStateMine, "c"); !ok || err != nil {
		t.Fatalf("read while locked = %v %v", ok, err)
	}
	rows, err := d.AdminListArtifacts(ctx, issuer, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ArtifactID == p1 && (r.StateBytes != 110 || r.StateKeys != 2) {
			t.Fatalf("admin row = %+v", r)
		}
	}
}

func TestArtifactStateConcurrentWrites(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	issuer := "hub-" + artifactRandID("")
	id := stateTestPage(t, d, issuer, "owner-a", now).ArtifactID
	// Six writers race every run (about a dozen If-Match conflicts with no load, more under it) and keep what this test
	// checks: no lost update, one revision per write, exact usage. Twelve took 11-12 s on the test machine's full run,
	// where every retry's round trip is slower and the conflicts grow with the square of the writers.
	const writers = 6
	var wg sync.WaitGroup
	errs := make(chan error, writers*2)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Each writer creates its own key and bumps a shared counter with If-Match, retrying on conflict.
			if _, err := d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStateMine, Key: fmt.Sprintf("k%02d", i), Value: stateValue(`"x"`), By: ArtifactStateByOwnerPage, Limits: stateTestLimits()}); err != nil {
				errs <- err
				return
			}
			for {
				cur, ok, err := d.GetArtifactState(ctx, issuer, "owner-a", id, ArtifactStatePublicRead, "count")
				if err != nil {
					errs <- err
					return
				}
				n, ifMatch := 0, revPtr(0)
				if ok {
					_ = json.Unmarshal(cur.Value, &n)
					ifMatch = revPtr(cur.Revision)
				}
				_, err = d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStatePublicRead, Key: "count", Value: stateValue(fmt.Sprint(n + 1)), IfMatch: ifMatch, By: ArtifactStateByOwnerPage, Limits: stateTestLimits()})
				if errors.Is(err, ErrArtifactStateConflict) {
					continue
				}
				if err != nil {
					errs <- err
				}
				return
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	cur, _, err := d.GetArtifactState(ctx, issuer, "owner-a", id, ArtifactStatePublicRead, "count")
	if err != nil || string(cur.Value) != fmt.Sprint(writers) || cur.Revision != writers {
		t.Fatalf("counter = %s rev %d %v, want %d", cur.Value, cur.Revision, err, writers)
	}
	u, _ := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id)
	if u.MineKeys != writers || u.MineBytes != int64(writers*3) || u.PublicReadKeys != 1 || u.PublicReadBytes != int64(len(fmt.Sprint(writers))) {
		t.Fatalf("usage after concurrent writes = %+v", u)
	}
}

func TestArtifactStateFollowsThePageLifecycle(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	issuer := "hub-" + artifactRandID("")
	art := stateTestPage(t, d, issuer, "owner-a", now)
	id := art.ArtifactID
	if _, err := d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStateMine, Key: "todos", Value: stateValue(`[1]`), By: ArtifactStateByOwnerPage}); err != nil {
		t.Fatal(err)
	}
	keeps := func(step string) {
		t.Helper()
		if _, ok, err := d.GetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, "todos"); !ok || err != nil {
			t.Fatalf("data lost after %s: %v %v", step, ok, err)
		}
	}
	// A new version, then rolling back to the first.
	sha2 := strings.Repeat("b", 64)
	if err := d.UpsertArtifactBlob(ctx, sha2, 10, now); err != nil {
		t.Fatal(err)
	}
	art, _ = stateTestPublish(t, d, issuer, "owner-a", id, sha2, now.Add(time.Second))
	if art.ArtifactID != id || art.CurrentVersion != 2 {
		t.Fatalf("new version = %+v", art)
	}
	keeps("a new version")
	art, err := d.RestoreArtifactVersionForOwner(ctx, issuer, "owner-a", id, 1, art.Revision, "test", 20, now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	keeps("rollback")
	art, err = d.RevokeArtifactForOwner(ctx, issuer, "owner-a", id, art.Revision, "", now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	keeps("takedown")
	art, err = d.RepublishArtifactForOwner(ctx, issuer, "owner-a", id, art.Revision, artifactRandID("th_"), "sealed-2", nil, "", 100, now.Add(4*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	keeps("republish with a new link")

	// A preview of the page never touches its data, and its own data goes with the preview.
	previewHash := artifactRandID("ph_")
	if err := d.CreateArtifactPreview(ctx, PublishedArtifactPreview{TokenHash: previewHash, Issuer: issuer, OwnerSubject: "owner-a", TargetKind: "artifact", TargetID: id, TargetRevision: art.Revision, ExpiresAt: now.Add(5 * time.Minute), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := d.GetArtifactPreviewState(ctx, previewHash, ArtifactStateMine, "todos", now); ok || err != nil {
		t.Fatalf("preview sees the page's data: %v %v", ok, err)
	}
	prevLim := ArtifactStateLimits{MaxValueBytes: 100, MaxPageBytes: 20, MaxPageKeys: 2}
	pset := func(key, value string, ifMatch *int64) (ArtifactStateItem, error) {
		return d.SetArtifactPreviewState(ctx, previewHash, ArtifactStateWrite{Scope: ArtifactStateMine, Key: key, Value: stateValue(value), IfMatch: ifMatch, Limits: prevLim, Now: now})
	}
	if it, err := pset("todos", `"preview"`, revPtr(0)); err != nil || it.Revision != 1 {
		t.Fatalf("preview write = %+v %v", it, err)
	}
	if _, err := pset("todos", `"x"`, revPtr(0)); !errors.Is(err, ErrArtifactStateConflict) {
		t.Fatalf("preview If-Match = %v", err)
	}
	if _, err := pset("second", `"0123456789abc"`, nil); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("preview bytes = %v", err)
	}
	if _, err := pset("second", `1`, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := pset("third", `1`, nil); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("preview keys = %v", err)
	}
	if got, _, _ := d.GetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateMine, "todos"); string(got.Value) != `[1]` {
		t.Fatalf("a preview write changed the page's data: %s", got.Value)
	}
	if page, err := d.ListArtifactPreviewState(ctx, previewHash, ArtifactStateMine, ArtifactStateListOptions{IncludeValues: true}, now); err != nil || len(page.Items) != 2 {
		t.Fatalf("preview list = %+v %v", page, err)
	}
	if deleted, err := d.DeleteArtifactPreviewState(ctx, previewHash, ArtifactStateDelete{Scope: ArtifactStateMine, Key: "second"}); !deleted || err != nil {
		t.Fatalf("preview delete = %v %v", deleted, err)
	}
	if _, err := d.SweepArtifactGarbage(ctx, now.Add(10*time.Minute), now); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM published_artifact_preview_state WHERE preview_token_hash = $1`, previewHash).Scan(&left); err != nil || left != 0 {
		t.Fatalf("preview data after the preview expired = %d %v", left, err)
	}
	if _, err := pset("todos", `1`, nil); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("write to an expired preview = %v", err)
	}
	keeps("a preview")

	// Permanent deletion takes the data and its usage row in the same transaction.
	art, err = d.RevokeArtifactForOwner(ctx, issuer, "owner-a", id, art.Revision, "", now.Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.PermanentDeleteArtifactForOwner(ctx, issuer, "owner-a", id, art.Revision, "", now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := d.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM published_artifact_state WHERE artifact_id = $1) +
		(SELECT count(*) FROM published_artifact_state_meta WHERE artifact_id = $1)`, id).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows left after permanent deletion = %d %v", rows, err)
	}
	var audit string
	if err := d.pool.QueryRow(ctx, `SELECT action || administrator || reason FROM published_artifact_audit WHERE artifact_id = $1`, id).Scan(&audit); err != nil || strings.Contains(audit, "todos") {
		t.Fatalf("audit = %q %v", audit, err)
	}
}

func TestArtifactOwnerSessions(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	issuer := "hub-" + artifactRandID("")
	owner := "hub:" + issuer
	makeDevice := func(kind string) string {
		t.Helper()
		id := artifactRandID("dev_")
		if err := d.CreateDeviceToken(ctx, DeviceToken{ID: id, Name: "browser", Kind: kind, Role: "full"}, artifactRandID("tok_")); err != nil {
			t.Fatal(err)
		}
		return id
	}
	const ttl = 30 * 24 * time.Hour
	claim := func(cred, subject string, expires time.Time) (code string) {
		t.Helper()
		code = artifactRandID("code_")
		if err := d.CreateArtifactOwnerClaim(ctx, ArtifactOwnerClaim{SessionID: artifactRandID("aos_"), Issuer: issuer, OwnerSubject: subject, CredentialID: cred,
			ClaimCodeHash: "h:" + code, ClaimExpiresAt: expires, ReturnTo: "/s/tok/", CreatedAt: now}); err != nil {
			t.Fatal(err)
		}
		return code
	}
	phone := makeDevice("ios")

	// Claim once; a replay, an expired code and an unknown code fail.
	code := claim(phone, owner, now.Add(time.Minute))
	s, err := d.ClaimArtifactOwnerSession(ctx, "h:"+code, "sid-1", strings.Repeat("U", 300), ttl, now)
	if err != nil || s.ReturnTo != "/s/tok/" || s.OwnerSubject != owner || !s.ExpiresAt.Equal(now.Add(ttl)) {
		t.Fatalf("claim = %+v %v", s, err)
	}
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+code, "sid-2", "", ttl, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("replayed claim = %v", err)
	}
	expired := claim(phone, owner, now.Add(-time.Second))
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+expired, "sid-3", "", ttl, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("expired claim = %v", err)
	}
	var ua string
	if err := d.pool.QueryRow(ctx, `SELECT user_agent FROM published_artifact_owner_sessions WHERE cookie_sid_hash = 'sid-1'`).Scan(&ua); err != nil || len(ua) != 200 {
		t.Fatalf("user agent = %d %v", len(ua), err)
	}

	// Lookup, then sliding renewal after an hour.
	got, renewed, err := d.LookupArtifactOwnerSession(ctx, "sid-1", ttl, time.Hour, now.Add(30*time.Minute))
	if err != nil || renewed || got.SessionID != s.SessionID {
		t.Fatalf("lookup = %+v %v %v", got, renewed, err)
	}
	later := now.Add(2 * time.Hour)
	got, renewed, err = d.LookupArtifactOwnerSession(ctx, "sid-1", ttl, time.Hour, later)
	if err != nil || !renewed || !got.ExpiresAt.Equal(later.Add(ttl)) {
		t.Fatalf("renewal = %+v %v %v", got, renewed, err)
	}
	if _, _, err := d.LookupArtifactOwnerSession(ctx, "sid-1", ttl, time.Hour, later.Add(ttl+time.Second)); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("expired session = %v", err)
	}
	if _, _, err := d.LookupArtifactOwnerSession(ctx, "sid-x", ttl, time.Hour, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("unknown session = %v", err)
	}

	// Signing out in one browser.
	if ok, err := d.RevokeArtifactOwnerSession(ctx, "sid-1", now); !ok || err != nil {
		t.Fatalf("sign out = %v %v", ok, err)
	}
	if _, _, err := d.LookupArtifactOwnerSession(ctx, "sid-1", ttl, time.Hour, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("signed-out session = %v", err)
	}

	// Removing the issuing device ends its sessions; claims from it fail too.
	laptop := makeDevice("web")
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+claim(laptop, owner, now.Add(time.Minute)), "sid-laptop", "", ttl, now); err != nil {
		t.Fatal(err)
	}
	pending := claim(laptop, owner, now.Add(time.Minute))
	if ok, err := d.RevokeDeviceToken(ctx, laptop); !ok || err != nil {
		t.Fatalf("revoke device = %v %v", ok, err)
	}
	if _, _, err := d.LookupArtifactOwnerSession(ctx, "sid-laptop", ttl, time.Hour, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("session of a removed device = %v", err)
	}
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+pending, "sid-pending", "", ttl, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("claim of a removed device = %v", err)
	}
	// A device that is not an interactive owner device never gets a session.
	node := makeDevice("node")
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+claim(node, owner, now.Add(time.Minute)), "sid-node", "", ttl, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("node credential claim = %v", err)
	}

	// Sign out everywhere.
	for i, sid := range []string{"sid-a", "sid-b"} {
		if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+claim(phone, owner, now.Add(time.Minute)), sid, "", ttl, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	unused := claim(phone, owner, now.Add(time.Minute))
	n, err := d.RevokeAllArtifactOwnerSessions(ctx, issuer, owner, now)
	// Every row not yet revoked: the two sessions, the unused code, and the earlier expired, removed-device and node rows.
	if err != nil || n != 7 {
		t.Fatalf("revoke all = %d %v", n, err)
	}
	for _, sid := range []string{"sid-a", "sid-b"} {
		if _, _, err := d.LookupArtifactOwnerSession(ctx, sid, ttl, time.Hour, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
			t.Fatalf("%s after revoke all = %v", sid, err)
		}
	}
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+unused, "sid-c", "", ttl, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("unused claim after revoke all = %v", err)
	}

	// Enrolling owners ends single-user sessions; an enrolled device's session follows its binding.
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+claim(phone, owner, now.Add(time.Minute)), "sid-single", "", ttl, now); err != nil {
		t.Fatal(err)
	}
	sub, err := d.CreateOwnerSubject(ctx, issuer, "Owner", "admin-1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.LookupArtifactOwnerSession(ctx, "sid-single", ttl, time.Hour, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("single-user session after enrollment = %v", err)
	}
	if _, err := d.EnrollOwner(ctx, issuer, phone, sub.Subject, "admin-1", "enroll", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+claim(phone, sub.Subject, now.Add(time.Minute)), "sid-enrolled", "", ttl, now); err != nil {
		t.Fatalf("enrolled claim = %v", err)
	}
	if _, err := d.ClaimArtifactOwnerSession(ctx, "h:"+claim(phone, "someone-else", now.Add(time.Minute)), "sid-wrong", "", ttl, now); !errors.Is(err, ErrArtifactOwnerSessionInvalid) {
		t.Fatalf("claim for another subject = %v", err)
	}

	// The sweep removes unclaimed expired codes and sessions expired or revoked over a week ago.
	if _, err := d.SweepArtifactGarbage(ctx, now.Add(8*24*time.Hour), now); err != nil {
		t.Fatal(err)
	}
	var left []string
	rows, err := d.pool.Query(ctx, `SELECT COALESCE(cookie_sid_hash, 'unclaimed') FROM published_artifact_owner_sessions WHERE issuer = $1 ORDER BY 1`, issuer)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		left = append(left, v)
	}
	rows.Close()
	if strings.Join(left, ",") != "sid-enrolled,sid-single" {
		t.Fatalf("after sweep = %v", left)
	}
}
