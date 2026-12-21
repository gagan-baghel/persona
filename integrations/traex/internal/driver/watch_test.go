package driver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"

	"github.com/nwverse/persona/integrations/traex/internal/fakenode"
)

func TestSyncDiskEmitsCompleteItemsBeforePartialTrailingLine(t *testing.T) {
	home := t.TempDir()
	sockDir, err := os.MkdirTemp("/tmp", "traex-watch-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	node := fakenode.Start(t, fakenode.Options{Dir: sockDir})

	id := "11111111-2222-4333-8444-555555555555"
	day := filepath.Join(home, "sessions", "2026", "12", "21")
	if err := os.MkdirAll(day, 0o755); err != nil {
		t.Fatal(err)
	}
	rolloutPath := filepath.Join(day, "rollout-2026-12-21T10-00-00-"+id+".jsonl")
	seed := metaLine(id) + "\n" +
		`{"timestamp":"2026-12-21T10:00:01Z","type":"response_item","payload":{"type":"message","id":"seed-1","role":"assistant","content":[{"type":"output_text","text":"initial reply"}]}}` + "\n"
	if err := os.WriteFile(rolloutPath, []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	d, err := New(Config{
		Home:         home,
		SocketPath:   node.SocketPath,
		PollInterval: time.Hour,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = d.Close()
	})
	if err := d.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	readyCtx, readyCancel := context.WithTimeout(ctx, 5*time.Second)
	defer readyCancel()
	if _, err := d.WaitReady(readyCtx); err != nil {
		t.Fatalf("WaitReady: %v", err)
	}

	st := d.stateFor(id)
	d.mu.Lock()
	st.AppThread = id
	d.mu.Unlock()

	// First syncDisk seeds baseline cursor at end of seed (seq 1).
	d.syncDisk(st, id, id)
	d.mu.Lock()
	seededCursor := st.cursor
	d.mu.Unlock()
	if seededCursor != int64(len(seed)) {
		t.Fatalf("seeded cursor = %d, want %d", seededCursor, len(seed))
	}

	// Append one complete user line plus an unterminated partial assistant line.
	completeUser := `{"timestamp":"2026-12-21T10:00:02Z","type":"response_item","payload":{"type":"message","id":"user-2","role":"user","content":[{"type":"input_text","text":"next prompt"}]}}` + "\n"
	partialHead := `{"timestamp":"2026-12-21T10:00:03Z","type":"response_item","payload":{"type":"message","id":"asst-4","role":"assistant","content":[{"type":"output_text","text":"partial `
	partialTail := `now complete"}]}}` + "\n"

	f, err := os.OpenFile(rolloutPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(completeUser + partialHead); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	// Emitting a live item calls syncDisk first so the durable user prompt
	// receives seq 2 before the live assistant item takes seq 3.
	d.emitLiveItem(id, runtimesdk.SessionItem{
		ID:   "live-3",
		Kind: "text",
		Role: "assistant",
		Text: "live assistant item",
	})

	wantCursorAfterComplete := int64(len(seed) + len(completeUser))
	d.mu.Lock()
	gotCursor := st.cursor
	d.mu.Unlock()
	if gotCursor != wantCursorAfterComplete {
		t.Fatalf("cursor after complete+partial = %d, want %d (end of complete line before partial fragment)", gotCursor, wantCursorAfterComplete)
	}

	// Flush the remainder of the partial line and sync again.
	f, err = os.OpenFile(rolloutPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(partialTail); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	d.syncDisk(st, id, id)

	wantFinalCursor := wantCursorAfterComplete + int64(len(partialHead)+len(partialTail))
	d.mu.Lock()
	gotFinalCursor := st.cursor
	d.mu.Unlock()
	if gotFinalCursor != wantFinalCursor {
		t.Fatalf("final cursor = %d, want %d", gotFinalCursor, wantFinalCursor)
	}

	// Round-trip one RPC over the single ordered runtime.sock stream so every
	// preceding session.items notification has been recorded by the fake node.
	waitCtx, waitCancel := context.WithTimeout(ctx, 5*time.Second)
	defer waitCancel()
	if err := node.Call(waitCtx, "session.list", map[string]any{}, nil); err != nil {
		t.Fatalf("flush RPC: %v", err)
	}

	var pushed []runtimesdk.SessionItem
	for _, ev := range node.EventsNamed("session.items") {
		var batch runtimesdk.SessionItemsEvent
		if json.Unmarshal(ev.Params, &batch) != nil || batch.SessionID != id {
			continue
		}
		pushed = append(pushed, batch.Items...)
	}
	wantOrder := []struct {
		id  string
		seq int64
	}{
		{"user-2", 2},
		{"live-3", 3},
		{"asst-4", 4},
	}
	if len(pushed) != len(wantOrder) {
		t.Fatalf("pushed %d items, want %d: %+v", len(pushed), len(wantOrder), pushed)
	}
	for i, want := range wantOrder {
		if pushed[i].ID != want.id || pushed[i].Seq != want.seq {
			t.Fatalf("pushed[%d] = (%q, seq %d), want (%q, seq %d); all=%+v",
				i, pushed[i].ID, pushed[i].Seq, want.id, want.seq, pushed)
		}
	}
}
