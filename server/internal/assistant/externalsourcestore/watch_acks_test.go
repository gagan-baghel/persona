package externalsourcestore_test

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	w "github.com/nwverse/persona/server/internal/assistantwire"
)

func TestExternalWatchAckTextRoundTrips(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	saved, err := d.CreateExternalWatch(ctx, "watch_ack_roundtrip", w.ExternalWatchInput{
		Title:       "Alice",
		ExternalRef: ref{Provider: "lark", Container: node{Kind: "chat", ID: "oc_ack_roundtrip"}},
		OnMatch:     w.ExternalWatchActionNotify,
		AckText:     `Got it, I'll reply soon: "50%" & <b>ok</b>`,
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	read, found, err := d.ExternalWatch(ctx, saved.ID)
	if err != nil || !found || read.AckText != saved.AckText || read.AckText != `Got it, I'll reply soon: "50%" & <b>ok</b>` {
		t.Fatalf("read back %+v, %v, %v", read, found, err)
	}
	plain, err := d.CreateExternalWatch(ctx, "watch_ack_plain", w.ExternalWatchInput{
		ExternalRef: ref{Provider: "lark", Container: node{Kind: "chat", ID: "oc_ack_plain"}},
		OnMatch:     w.ExternalWatchActionNotify,
	}, now)
	if err != nil || plain.AckText != "" {
		t.Fatalf("a rule without ack_text: %+v, %v", plain, err)
	}
	claimed, _, err := d.ClaimExternalWatchHit(ctx, saved.ID, "ev-ack", now)
	if err != nil || claimed.AckText != saved.AckText {
		t.Fatalf("claimed hit %+v, %v", claimed, err)
	}
}

func ackRule(t *testing.T, d *repositorystore.Store, id string, now time.Time) w.ExternalWatchID {
	t.Helper()
	watch, err := d.CreateExternalWatch(t.Context(), w.ExternalWatchID(id), w.ExternalWatchInput{
		ExternalRef: ref{Provider: "lark", Container: node{Kind: "chat", ID: w.ExternalRefID("oc_" + id)}},
		OnMatch:     w.ExternalWatchActionNotify,
		AckText:     "Noted.",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return watch.ID
}

func ackRows(t *testing.T, d *repositorystore.Store, id w.ExternalWatchID) int {
	t.Helper()
	var n int
	if err := d.QueryRow(t.Context(), `SELECT count(*) FROM assistant_external_watch_acks WHERE watch_id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestClaimExternalWatchAckWindowAndHourlyCap(t *testing.T) {
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	id := ackRule(t, d, "watch_ack_window", now)
	claim := func(thread string, at time.Time) bool {
		t.Helper()
		ok, err := d.ClaimExternalWatchAck(t.Context(), id, "lark\n"+thread, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim("win_a", now) {
		t.Fatal("the first reply into a chat was refused")
	}
	if claim("win_a", now.Add(30*time.Minute)) || claim("win_a", now.Add(59*time.Minute)) {
		t.Fatal("a second reply into the same chat within the hour was allowed")
	}
	later := now.Add(time.Hour + time.Second)
	if !claim("win_a", later) {
		t.Fatal("a reply into the same chat after the hour was refused")
	}
	for i := range 9 {
		if !claim(fmt.Sprintf("win_cap_%d", i), later) {
			t.Fatalf("reply %d of 10 in the hour was refused", i+2)
		}
	}
	if claim("win_cap_9", later) {
		t.Fatal("an 11th reply in the hour was allowed")
	}
	if got := ackRows(t, d, id); got != 10 {
		t.Fatalf("rows %d, want 10", got)
	}
	if !claim("win_cap_9", later.Add(time.Hour+time.Second)) {
		t.Fatal("a reply after the hourly cap expired was refused")
	}
	if got := ackRows(t, d, id); got != 1 {
		t.Fatalf("expired rows were kept: %d rows, want 1", got)
	}
	if ok, err := d.ClaimExternalWatchAck(t.Context(), "watch_missing", "lark\nwin_a", now); ok || err != nil {
		t.Fatalf("a missing watch: %v, %v", ok, err)
	}
}

func TestClaimExternalWatchAckOncePerChatAcrossRules(t *testing.T) {
	d := open(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	first := ackRule(t, d, "watch_ack_first", now)
	second := ackRule(t, d, "watch_ack_second", now)
	claim := func(id w.ExternalWatchID, at time.Time) bool {
		t.Helper()
		ok, err := d.ClaimExternalWatchAck(t.Context(), id, "lark\nacross_shared", at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim(first, now) {
		t.Fatal("the first rule was refused")
	}
	if claim(second, now.Add(10*time.Minute)) {
		t.Fatal("a second rule replied into the same chat within the hour")
	}
	if !claim(second, now.Add(time.Hour+time.Second)) {
		t.Fatal("the second rule was refused after the hour")
	}
	if ackRows(t, d, first) != 0 || ackRows(t, d, second) != 1 {
		t.Fatalf("rows: first %d, second %d", ackRows(t, d, first), ackRows(t, d, second))
	}
	if claim(first, now.Add(time.Hour+2*time.Second)) {
		t.Fatal("the first rule replied again right after the second")
	}
}

func TestClaimExternalWatchAckOutlivesADeletedRule(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	original := ackRule(t, d, "watch_ack_deleted", now)
	if ok, err := d.ClaimExternalWatchAck(ctx, original, "lark\ndeleted_shared", now); !ok || err != nil {
		t.Fatalf("first claim: %v, %v", ok, err)
	}
	if err := d.DeleteExternalWatch(ctx, original); err != nil {
		t.Fatal(err)
	}
	if ackRows(t, d, original) != 1 {
		t.Fatal("deleting the rule removed the chat's cooldown")
	}
	again := ackRule(t, d, "watch_ack_recreated", now)
	if ok, err := d.ClaimExternalWatchAck(ctx, again, "lark\ndeleted_shared", now.Add(10*time.Minute)); ok || err != nil {
		t.Fatalf("a recreated rule replied into the same chat within the hour: %v, %v", ok, err)
	}
	if ok, err := d.ClaimExternalWatchAck(ctx, again, "lark\ndeleted_other", now.Add(time.Hour+time.Second)); !ok || err != nil {
		t.Fatalf("a later claim: %v, %v", ok, err)
	}
	if got := ackRows(t, d, original); got != 0 {
		t.Fatalf("the deleted rule's expired row was kept: %d", got)
	}
	if ok, err := d.ClaimExternalWatchAck(ctx, original, "lark\ndeleted_shared", now.Add(2*time.Hour)); ok || err != nil {
		t.Fatalf("a deleted rule claimed a reply: %v, %v", ok, err)
	}
}

func TestClaimExternalWatchAckConcurrent(t *testing.T) {
	d := open(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Microsecond)
	id := ackRule(t, d, "watch_ack_race", now)
	race := func(n int, claim func(int) (bool, error)) int32 {
		var won atomic.Int32
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				ok, err := claim(i)
				if err != nil {
					t.Errorf("claim: %v", err)
				}
				if ok {
					won.Add(1)
				}
			})
		}
		wg.Wait()
		return won.Load()
	}
	if got := race(8, func(int) (bool, error) { return d.ClaimExternalWatchAck(ctx, id, "lark\nrace_same", now) }); got != 1 {
		t.Fatalf("racing claims for one chat won %d times, want 1", got)
	}
	if got := race(15, func(i int) (bool, error) {
		return d.ClaimExternalWatchAck(ctx, id, fmt.Sprintf("lark\nrace_many_%d", i), now)
	}); got != 9 {
		t.Fatalf("racing claims across chats won %d times, want the 9 left of the hourly 10", got)
	}
	rules := make([]w.ExternalWatchID, 6)
	for i := range rules {
		rules[i] = ackRule(t, d, fmt.Sprintf("watch_ack_rival_%d", i), now)
	}
	if got := race(len(rules), func(i int) (bool, error) {
		return d.ClaimExternalWatchAck(ctx, rules[i], "lark\nrace_rivals", now)
	}); got != 1 {
		t.Fatalf("rules racing for one chat won %d times, want 1", got)
	}
}
