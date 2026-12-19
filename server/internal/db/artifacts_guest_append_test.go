package db

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"
)

// The guest-append scope of published page storage (#27556).

func TestArtifactGuestAppendKey(t *testing.T) {
	at := time.UnixMilli(1_765_000_000_123)
	key, err := NewArtifactGuestAppendKey("thread-1/", at)
	if err != nil || !strings.HasPrefix(key, "thread-1/1765000000123-") || len(key) != len("thread-1/")+artifactGuestAppendIDBytes || !ValidArtifactStateKey(key) {
		t.Fatalf("key = %q %v", key, err)
	}
	if other, _ := NewArtifactGuestAppendKey("thread-1/", at); other == key {
		t.Fatal("two keys of one millisecond are equal")
	}
	var keys []string
	for i := range 5 {
		k, _ := NewArtifactGuestAppendKey("", at.Add(time.Duration(4-i)*time.Second))
		keys = append(keys, k)
	}
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	for i := range keys {
		if sorted[i] != keys[len(keys)-1-i] {
			t.Fatalf("keys do not sort by time: %v", sorted)
		}
	}
	if k, err := NewArtifactGuestAppendKey(strings.Repeat("p", ArtifactGuestAppendMaxPrefixBytes), at); err != nil || len(k) != ArtifactStateMaxKeyBytes {
		t.Fatalf("longest prefix = %q %v", k, err)
	}
	for _, bad := range []string{strings.Repeat("p", ArtifactGuestAppendMaxPrefixBytes+1), "a..b/", "a b", "é/"} {
		if _, err := NewArtifactGuestAppendKey(bad, at); !errors.Is(err, ErrArtifactStateInvalidKey) {
			t.Fatalf("prefix %q = %v", bad, err)
		}
	}
	if !ValidArtifactStateScope(ArtifactStateGuestAppend) || ValidArtifactStateScope("guest") {
		t.Fatal("scope validation")
	}
}

func TestArtifactGuestAppendStore(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	issuer := "hub-" + artifactRandID("")
	art := stateTestPage(t, d, issuer, "owner-a", now)
	id := art.ArtifactID
	lim := ArtifactStateLimits{MaxValueBytes: 64, MaxPageKeys: 3, MaxPageBytes: 100, MaxOwnerBytes: 100 << 20, MaxHubBytes: 1 << 30}
	add := func(owner, value, by string, l ArtifactStateLimits) (ArtifactStateItem, error) {
		key, err := NewArtifactGuestAppendKey("c/", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return d.AppendArtifactState(ctx, issuer, owner, id, ArtifactStateAppend{Key: key, Value: stateValue(value), By: by, Limits: l, Now: time.Now().UTC()})
	}

	// Off for every new page; turning it on bumps the revision once.
	if art.GuestAppendEnabled {
		t.Fatal("a new page takes guest entries")
	}
	if _, err := add("owner-a", `"hi"`, ArtifactStateByGuest, lim); !errors.Is(err, ErrArtifactGuestAppendDisabled) {
		t.Fatalf("append while off = %v", err)
	}
	on, err := d.SetArtifactGuestAppend(ctx, issuer, "owner-a", id, true, now)
	if err != nil || !on.GuestAppendEnabled || on.Revision != art.Revision+1 {
		t.Fatalf("turn on = %+v %v", on, err)
	}
	if again, err := d.SetArtifactGuestAppend(ctx, issuer, "owner-a", id, true, now); err != nil || again.Revision != on.Revision {
		t.Fatalf("turn on again = rev %d %v", again.Revision, err)
	}
	if _, err := d.SetArtifactGuestAppend(ctx, issuer, "owner-b", id, true, now); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("another owner's switch = %v", err)
	}

	// Entries: scope, writer, revision 1; never set, never with another writer, never under a taken key.
	first, err := add("owner-a", `{ "text" : "hello" }`, ArtifactStateByGuest, lim)
	if err != nil || first.Scope != ArtifactStateGuestAppend || first.UpdatedBy != ArtifactStateByGuest || first.Revision != 1 || string(first.Value) != `{"text":"hello"}` {
		t.Fatalf("append = %+v %v", first, err)
	}
	if _, err := add("owner-a", `"reply"`, ArtifactStateByOwnerPage, lim); err != nil {
		t.Fatalf("owner page append = %v", err)
	}
	if _, err := add("owner-a", `"x"`, ArtifactStateByAssistant, lim); err == nil {
		t.Fatal("the assistant appended an entry")
	}
	if _, err := d.AppendArtifactState(ctx, issuer, "owner-a", id, ArtifactStateAppend{Key: first.Key, Value: stateValue(`"dup"`), By: ArtifactStateByGuest, Limits: lim, Now: now}); !errors.Is(err, ErrArtifactStateConflict) {
		t.Fatalf("append under a taken key = %v", err)
	}
	if _, err := d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStateGuestAppend, Key: first.Key, Value: stateValue(`"edit"`), By: ArtifactStateByOwnerApp}); !errors.Is(err, ErrArtifactStateAppendOnly) {
		t.Fatalf("set of a guest entry = %v", err)
	}
	if _, err := add("owner-b", `"x"`, ArtifactStateByGuest, lim); !errors.Is(err, ErrArtifactNotFound) {
		t.Fatalf("append to another owner's page = %v", err)
	}

	// The scope's own caps: one value, the entry count and the bytes; the owner's page quota is apart from them.
	if _, err := add("owner-a", `"`+strings.Repeat("v", 63)+`"`, ArtifactStateByGuest, lim); !errors.Is(err, ErrArtifactStateValueTooLarge) {
		t.Fatalf("value past the cap = %v", err)
	}
	if _, err := add("owner-a", `1`, ArtifactStateByGuest, lim); err != nil {
		t.Fatalf("third entry = %v", err)
	}
	if _, err := add("owner-a", `2`, ArtifactStateByGuest, lim); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("entry past the count cap = %v", err)
	}
	wide := lim
	wide.MaxPageKeys, wide.MaxValueBytes = 10, 200
	if _, err := add("owner-a", `"`+strings.Repeat("b", 78)+`"`, ArtifactStateByGuest, wide); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("entry past the byte cap = %v", err)
	}
	if _, err := d.SetArtifactState(ctx, issuer, "owner-a", id, ArtifactStateWrite{Scope: ArtifactStateMine, Key: "own", Value: stateValue(`"mine"`), By: ArtifactStateByOwnerPage,
		Limits: ArtifactStateLimits{MaxPageKeys: 1, MaxPageBytes: 10}}); err != nil {
		t.Fatalf("owner write with guest entries stored = %v", err)
	}
	u, err := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id)
	if err != nil || u.GuestAppendKeys != 3 || u.Keys() != 1 || u.TotalKeys() != 4 || u.TotalBytes() != u.Bytes()+u.GuestAppendBytes {
		t.Fatalf("usage = %+v %v", u, err)
	}

	// Guest bytes count toward the owner's and the hub's totals, and Hub Admin's per-page totals.
	ownerBytes, hubBytes, err := d.ArtifactStateTotals(ctx, issuer, "owner-a")
	if err != nil || ownerBytes != u.TotalBytes() || hubBytes < ownerBytes {
		t.Fatalf("totals = %d %d %v", ownerBytes, hubBytes, err)
	}
	rows, err := d.AdminListArtifacts(ctx, issuer, 10)
	if err != nil || len(rows) != 1 || rows[0].StateBytes != u.TotalBytes() || rows[0].StateKeys != u.TotalKeys() {
		t.Fatalf("admin rows = %+v %v", rows, err)
	}
	tight := wide
	tight.MaxOwnerBytes = ownerBytes + 1
	if _, err := add("owner-a", `"zz"`, ArtifactStateByGuest, tight); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("entry past the owner total = %v", err)
	}

	// Read-only data stops appends; deletes and clears keep the counters right.
	setLocked := func(on bool) {
		if _, err := d.pool.Exec(ctx, `UPDATE published_artifacts SET owner_state_locked = $2 WHERE artifact_id = $1`, id, on); err != nil {
			t.Fatal(err)
		}
	}
	setLocked(true)
	if _, err := add("owner-a", `"z"`, ArtifactStateByGuest, wide); !errors.Is(err, ErrArtifactStateLocked) {
		t.Fatalf("append while read-only = %v", err)
	}
	setLocked(false)
	if deleted, err := d.DeleteArtifactState(ctx, issuer, "owner-a", id, ArtifactStateDelete{Scope: ArtifactStateGuestAppend, Key: first.Key, By: ArtifactStateByAssistant, Now: now}); !deleted || err != nil {
		t.Fatalf("delete a guest entry = %v %v", deleted, err)
	}
	if u2, _ := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id); u2.GuestAppendKeys != 2 || u2.GuestAppendBytes != u.GuestAppendBytes-int64(first.Bytes) {
		t.Fatalf("usage after delete = %+v", u2)
	}
	page, err := d.ListArtifactState(ctx, issuer, "owner-a", id, ArtifactStateGuestAppend, ArtifactStateListOptions{Prefix: "c/", IncludeValues: true})
	if err != nil || len(page.Items) != 2 || page.Items[0].Key >= page.Items[1].Key {
		t.Fatalf("list = %+v %v", page, err)
	}
	if n, err := d.ClearArtifactState(ctx, issuer, "owner-a", id, ArtifactStateGuestAppend, now); n != 2 || err != nil {
		t.Fatalf("clear guest entries = %d %v", n, err)
	}
	if u3, _ := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id); u3.GuestAppendKeys != 0 || u3.GuestAppendBytes != 0 || u3.MineKeys != 1 {
		t.Fatalf("usage after clear = %+v", u3)
	}
	if _, err := add("owner-a", `"after"`, ArtifactStateByGuest, wide); err != nil {
		t.Fatalf("append after clear = %v", err)
	}
	if n, err := d.ClearArtifactState(ctx, issuer, "owner-a", id, "", now); n != 2 || err != nil {
		t.Fatalf("clear all = %d %v", n, err)
	}
	if u4, _ := d.ArtifactStateUsageFor(ctx, issuer, "owner-a", id); u4.TotalKeys() != 0 || u4.TotalBytes() != 0 {
		t.Fatalf("usage after clearing all = %+v", u4)
	}

	// Turning it off keeps nothing new coming in.
	if off, err := d.SetArtifactGuestAppend(ctx, issuer, "owner-a", id, false, now); err != nil || off.GuestAppendEnabled {
		t.Fatalf("turn off = %+v %v", off, err)
	}
	if _, err := add("owner-a", `"late"`, ArtifactStateByGuest, wide); !errors.Is(err, ErrArtifactGuestAppendDisabled) {
		t.Fatalf("append after turning off = %v", err)
	}
}

func TestArtifactGuestAppendPreview(t *testing.T) {
	d := open(t)
	ctx := context.Background()
	now := time.Now().UTC()
	issuer := "hub-" + artifactRandID("")
	art := stateTestPage(t, d, issuer, "owner-a", now)
	previewHash := "ph_" + artifactRandID("")
	if err := d.CreateArtifactPreview(ctx, PublishedArtifactPreview{TokenHash: previewHash, Issuer: issuer, OwnerSubject: "owner-a", TargetKind: "artifact", TargetID: art.ArtifactID, TargetRevision: art.Revision, ExpiresAt: now.Add(5 * time.Minute), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	lim := ArtifactStateLimits{MaxValueBytes: 64, MaxPageKeys: 2, MaxPageBytes: 1000}
	add := func() (ArtifactStateItem, error) {
		key, _ := NewArtifactGuestAppendKey("", time.Now())
		return d.AppendArtifactPreviewState(ctx, previewHash, ArtifactStateAppend{Key: key, Value: stateValue(`"try"`), By: ArtifactStateByOwnerPage, Limits: lim, Now: now})
	}
	// A preview needs no switch; its caps hold, and its entries never reach the page.
	for range 2 {
		if it, err := add(); err != nil || it.Scope != ArtifactStateGuestAppend {
			t.Fatalf("preview append = %+v %v", it, err)
		}
	}
	if _, err := add(); !errors.Is(err, ErrArtifactStateQuotaExceeded) {
		t.Fatalf("preview append past the cap = %v", err)
	}
	if _, err := d.SetArtifactPreviewState(ctx, previewHash, ArtifactStateWrite{Scope: ArtifactStateGuestAppend, Key: "k", Value: stateValue(`1`), Now: now}); !errors.Is(err, ErrArtifactStateAppendOnly) {
		t.Fatalf("preview set of a guest entry = %v", err)
	}
	if u, err := d.ArtifactPreviewStateUsage(ctx, previewHash, now); err != nil || u.GuestAppendKeys != 2 || u.Keys() != 0 {
		t.Fatalf("preview usage = %+v %v", u, err)
	}
	if page, _ := d.ListArtifactState(ctx, issuer, "owner-a", art.ArtifactID, ArtifactStateGuestAppend, ArtifactStateListOptions{}); len(page.Items) != 0 {
		t.Fatalf("preview entries reached the page: %+v", page)
	}
}
