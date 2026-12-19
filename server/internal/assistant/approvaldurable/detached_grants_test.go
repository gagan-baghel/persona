package approvaldurable

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/commandgate"
	"github.com/nwverse/persona/server/internal/proto"
)

// grantMemStore is the two-method settings store the book persists to.
type grantMemStore struct {
	mu         sync.Mutex
	vals       map[string][]byte
	putErr     error
	settingErr error
	puts       int
}

func (s *grantMemStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settingErr != nil {
		return false, s.settingErr
	}
	raw, ok := s.vals[key]
	if !ok {
		return false, nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return false, err
	}
	return true, nil
}

func (s *grantMemStore) PutSetting(_ context.Context, key string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.putErr != nil {
		return s.putErr
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if s.vals == nil {
		s.vals = map[string][]byte{}
	}
	s.vals[key] = raw
	s.puts++
	return nil
}

func detachedGrantCard(id string) proto.Interaction {
	return proto.Interaction{
		ID: id, MachineID: "mac", SessionID: "s1", Cwd: "/home/u/.persona/assistant",
		ExecutionCwd: "/home/u/.persona/assistant", Kind: proto.IxPermission, OutwardWrite: true,
		ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"printf approved"}`),
		Detachable: true, Resumable: true,
		CreatedAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour).UTC(),
	}
}

func noJournal(context.Context, string, string, time.Time) (string, string, bool, bool, error) {
	return "", "", false, false, nil
}

func TestDetachedGrantBookPutConsumesExactlyOnce(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &DetachedGrantBook{}
	ix := detachedGrantCard("ix_one")
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if !b.Contains("ix_one") {
		t.Fatal("grant not held after Put")
	}

	retry := ix
	retry.ID = "ix_one_retry"
	res, ok, err := b.Consume(ctx, st, retry, noJournal, func(context.Context, string, string, func(string, time.Time) bool) {})
	if err != nil || !ok {
		t.Fatalf("first Consume = %+v ok=%v err=%v", res, ok, err)
	}
	if res.Allow == nil || !*res.Allow || res.ApprovalID != "ix_one" {
		t.Fatalf("consume resolution = %+v", res)
	}
	if b.Contains("ix_one") {
		t.Fatal("grant still present after consume")
	}

	// A second retry finds no grant and creates no Allow.
	if _, ok, err := b.Consume(ctx, st, retry, noJournal, func(context.Context, string, string, func(string, time.Time) bool) {}); err != nil || ok {
		t.Fatalf("second Consume ok=%v err=%v, want no match", ok, err)
	}
}

func TestDetachedGrantBookPutIsIdempotentButRejectsConflict(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &DetachedGrantBook{}
	ix := detachedGrantCard("ix_idem")
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatalf("repeated identical Apply must be idempotent: %v", err)
	}

	changed := ix
	changed.ToolInput = json.RawMessage(`{"command":"printf something else"}`)
	if err := b.Put(ctx, st, changed, proto.Resolution{}); err == nil {
		t.Fatal("a different grant under the same id must be refused")
	}
}

func TestDetachedGrantBookExpiresAndCaps(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	now := time.Now().UTC()
	expired := map[string]detachedGrant{
		"ix_old_expired": {Fingerprint: "fp-old", CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour)},
	}
	raw, _ := json.Marshal(expired)
	st.vals = map[string][]byte{DetachedGrantSetting: raw}

	b := &DetachedGrantBook{}
	if err := b.Put(ctx, st, detachedGrantCard("ix_new"), proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	if b.Contains("ix_old_expired") {
		t.Fatal("expired grant must be evicted on Put")
	}
	if !b.Contains("ix_new") {
		t.Fatal("new grant missing after Put")
	}

	// Capacity keeps at most detachedGrantKeep grants, evicting the oldest.
	capBook := &DetachedGrantBook{}
	capStore := &grantMemStore{}
	for i := 0; i < detachedGrantKeep+2; i++ {
		if err := capBook.Put(ctx, capStore, detachedGrantCard(fmt.Sprintf("ix_cap_%03d", i)), proto.Resolution{}); err != nil {
			t.Fatal(err)
		}
	}
	capBook.Lock()
	n := len(capBook.grants)
	capBook.Unlock()
	if n != detachedGrantKeep {
		t.Fatalf("grant count = %d, want cap %d", n, detachedGrantKeep)
	}
}

func TestDetachedGrantBookConsumeSaveFailureStaysFailClosed(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &DetachedGrantBook{}
	ix := detachedGrantCard("ix_failclosed")
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	saveErr := errors.New("synthetic grant write failure")
	st.putErr = saveErr
	retry := ix
	retry.ID = "ix_failclosed_retry"
	if _, ok, err := b.Consume(ctx, st, retry, noJournal, func(context.Context, string, string, func(string, time.Time) bool) {}); !errors.Is(err, saveErr) || ok {
		t.Fatalf("failed consume = ok=%v err=%v, want wrapped save error", ok, err)
	}
	if !b.Contains("ix_failclosed") {
		t.Fatal("a failed consume must retain the in-memory grant")
	}
	st.putErr = nil
	if _, ok, err := b.Consume(ctx, st, retry, noJournal, func(context.Context, string, string, func(string, time.Time) bool) {}); err != nil || !ok {
		t.Fatalf("retry after recovered write failed: ok=%v err=%v", ok, err)
	}
}

func TestDetachedGrantBookInlineConsumeRetires(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &DetachedGrantBook{}
	ix := detachedGrantCard("ix_inline")
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	fp, _ := commandgate.Fingerprint(ix)
	digest, _ := commandgate.StoredFingerprintDigest(fp)
	retry := ix
	retry.ContinueApprovalID = proto.ApprovalID("ix_inline")
	var matchFn func(string, time.Time) bool
	retired := false
	_, ok, err := b.Consume(ctx, st, retry, noJournal, func(_ context.Context, sessionID, id string, match func(string, time.Time) bool) {
		retired = true
		matchFn = match
		if sessionID != "s1" || id != "ix_inline" {
			t.Fatalf("retire hook args session=%q id=%q", sessionID, id)
		}
	})
	if err != nil || !ok {
		t.Fatalf("inline Consume ok=%v err=%v", ok, err)
	}
	if !retired || matchFn == nil {
		t.Fatal("inline consume must invoke the retire hook with a matcher")
	}
	if !matchFn(digest, time.Time{}) {
		t.Fatal("retire matcher must match the grant's canonical digest")
	}
	if matchFn("different-digest", time.Time{}) {
		t.Fatal("retire matcher must reject another digest")
	}
}

func TestDetachedGrantMatchesJournal(t *testing.T) {
	fp, err := commandgate.Fingerprint(detachedGrantCard("ix_j"))
	if err != nil {
		t.Fatal(err)
	}
	digest, ok := commandgate.StoredFingerprintDigest(fp)
	if !ok || digest == "" {
		t.Fatal("fingerprint did not yield a stored digest")
	}
	created := time.Now().Add(-time.Minute)
	updatedAfterGrant := created.Add(30 * time.Second) // the entry was last updated after this grant was born
	updatedBeforeGrant := created.Add(-30 * time.Second)

	// An entry updated at or after the grant's creation covers it regardless of status.
	if !DetachedGrantMatchesJournal(fp, created, "", updatedAfterGrant, "denied") {
		t.Fatal("entry newer than the grant creation must match")
	}
	if !DetachedGrantMatchesJournal(fp, created, "", created, "denied") {
		t.Fatal("an entry at the grant creation cutoff matches even when denied")
	}
	// A terminal entry older than a newer grant cannot cover that grant.
	for _, status := range []string{"denied", "expired", "cancelled", "covered"} {
		if DetachedGrantMatchesJournal(fp, created, "", updatedBeforeGrant, status) {
			t.Fatalf("terminal legacy status %q older than the grant must not match", status)
		}
	}
	// A non-terminal older entry still fails closed across the whole ID.
	if !DetachedGrantMatchesJournal(fp, created, "", updatedBeforeGrant, "failed") {
		t.Fatal("a non-terminal legacy status older than the grant must still match")
	}
	if !DetachedGrantMatchesJournal(fp, created, digest, updatedAfterGrant, "approved") {
		t.Fatal("canonical digest must match the grant fingerprint")
	}
	if DetachedGrantMatchesJournal(fp, created, "00000000000000000000000000000000", updatedAfterGrant, "approved") {
		t.Fatal("a different digest must not match")
	}
}

func TestDetachedGrantContinuationPending(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &DetachedGrantBook{}
	ix := detachedGrantCard("ix_pending")
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	fp, _ := commandgate.Fingerprint(ix)
	digest, _ := commandgate.StoredFingerprintDigest(fp)

	b.Lock()
	pending, err := b.ContinuationPendingLocked(ctx, st, "ix_pending", digest, time.Time{})
	b.Unlock()
	if err != nil || !pending {
		t.Fatalf("digest continuation pending=%v err=%v", pending, err)
	}

	b.Lock()
	pending, err = b.ContinuationPendingLocked(ctx, st, "ix_pending", "", time.Now().Add(time.Hour))
	b.Unlock()
	if err != nil || !pending {
		t.Fatalf("cutoff after creation should be pending: %v err=%v", pending, err)
	}
	b.Lock()
	pending, err = b.ContinuationPendingLocked(ctx, st, "ix_pending", "", time.Now().Add(-time.Hour))
	b.Unlock()
	if err != nil || pending {
		t.Fatalf("cutoff before creation must not be pending: pending=%v err=%v", pending, err)
	}
}

func TestDetachedGrantBookRevoke(t *testing.T) {
	ctx := context.Background()
	st := &grantMemStore{}
	b := &DetachedGrantBook{}
	ix := detachedGrantCard("ix_revoke")
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	alwaysMatch := func(string, time.Time) bool { return true }
	if err := b.Revoke(ctx, st, "ix_revoke", alwaysMatch); err != nil {
		t.Fatal(err)
	}
	if b.Contains("ix_revoke") {
		t.Fatal("matching revoke must remove the grant")
	}

	// A non-matching occurrence leaves the grant in place.
	if err := b.Put(ctx, st, ix, proto.Resolution{}); err != nil {
		t.Fatal(err)
	}
	if err := b.Revoke(ctx, st, "ix_revoke", func(string, time.Time) bool { return false }); err != nil {
		t.Fatal(err)
	}
	if !b.Contains("ix_revoke") {
		t.Fatal("non-matching revoke must keep the grant")
	}
}
