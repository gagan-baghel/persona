package kbhistory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
)

func TestMediaStagingRoundTripKeyIsolationAndRemove(t *testing.T) {
	data := t.TempDir()
	media := history.Media{Mime: "image/png", Data: []byte("png-bytes")}
	now := time.Now()

	if err := storeMediaStaging(data, testSource, "chat-a", "img-25", media, now); err != nil {
		t.Fatal(err)
	}
	got, ok := loadMediaStaging(data, testSource, "chat-a", "img-25")
	if !ok || string(got.Data) != string(media.Data) || got.Mime != media.Mime {
		t.Fatalf("load = %+v, %v; want %+v, true", got, ok, media)
	}
	if err := removeMediaStaging(data, testSource, "chat-a", "img-25"); err != nil {
		t.Fatal(err)
	}
	if _, ok := loadMediaStaging(data, testSource, "chat-a", "img-25"); ok {
		t.Fatal("removed staging entry still loads")
	}

	if err := storeMediaStaging(data, testSource, "chat-a", "img-25", media, now); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ source, chat, ref string }{
		{testSource, "chat-b", "img-25"},
		{"other-source", "chat-a", "img-25"},
		{testSource, "chat-a", "img-27"},
	} {
		if _, ok := loadMediaStaging(data, tc.source, tc.chat, tc.ref); ok {
			t.Fatalf("staging key leaked across %+v", tc)
		}
	}
}

func TestPruneMediaStagingByAge(t *testing.T) {
	data := t.TempDir()
	root := mediaStagingDir(data)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(root, "old.img")
	freshPath := filepath.Join(root, "fresh.img")
	if err := os.WriteFile(oldPath, make([]byte, 10), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshPath, make([]byte, 10), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-mediaStagingTTL - time.Hour)
	if err := os.Chtimes(oldPath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	// A crashed atomic write's temp file is removed by the prune too.
	tmpPath := filepath.Join(root, ".staging-leftover.tmp")
	if err := os.WriteFile(tmpPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := pruneMediaStaging(data, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("staging entry past TTL was kept")
	}
	if _, err := os.Stat(tmpPath); !os.IsNotExist(err) {
		t.Fatal("leftover staging temp file was kept")
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("fresh staging entry removed: %v", err)
	}
}

func TestPruneMediaStagingByByteCapEvictsOldest(t *testing.T) {
	data := t.TempDir()
	root := mediaStagingDir(data)
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	prevMax := mediaStagingMaxBytes
	mediaStagingMaxBytes = 25
	t.Cleanup(func() { mediaStagingMaxBytes = prevMax })

	bigOld := filepath.Join(root, "big-old.img")
	bigNew := filepath.Join(root, "big-new.img")
	if err := os.WriteFile(bigOld, make([]byte, 20), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bigNew, make([]byte, 20), 0o600); err != nil {
		t.Fatal(err)
	}
	older := time.Now().Add(-time.Hour)
	if err := os.Chtimes(bigOld, older, older); err != nil {
		t.Fatal(err)
	}
	if err := pruneMediaStaging(data, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bigOld); !os.IsNotExist(err) {
		t.Fatal("oldest staging entry should be evicted under the byte cap")
	}
	if _, err := os.Stat(bigNew); err != nil {
		t.Fatalf("newer staging entry should survive the cap: %v", err)
	}
}

// TestHistoryImageCutShortReusesSavedImageAcrossDriverRestart is the #26616 regression with a new driver object
// (as a process restart / NewDriver would create) between the aborted first run and the resume: the image bytes
// saved before the abort live in the on-disk staging cache, so img-25 is fetched from the source exactly once.
func TestHistoryImageCutShortReusesSavedImageAcrossDriverRestart(t *testing.T) {
	msgs := historyConv("a", 30, recentStart(30, time.Hour), time.Hour)
	msgs[25].Type, msgs[25].Media = "IMAGE", []string{"img-25"}
	msgs[27].Type, msgs[27].Media = "IMAGE", []string{"img-27"}
	var mu sync.Mutex
	asked := map[string]int{}
	src := &fakeHistory{info: history.ArchiveSource{ID: testSource, History: true, Media: true},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm"}}, convs: map[string][]history.SourceMessage{"a": msgs},
		media: func(ref string) (history.Media, error) {
			mu.Lock()
			defer mu.Unlock()
			asked[ref]++
			if ref == "img-27" && asked[ref] == 1 {
				return history.Media{}, &testWireError{Code: "MAIN_QUEUE_TIMEOUT"}
			}
			return history.Media{Mime: "image/png", Data: []byte("png")}, nil
		}}
	ht := newHistoryTest(t, src)
	ht.e.AttachmentDaysBySource = map[string]int{testSource: 3650}
	ht.d.notify = func(context.Context, string, historyReason) {}
	ht.plan(true, nil)
	ht.run()
	if stop, stopped := readStop(ht.e); !stopped || stop.Code != "call_timeout" {
		t.Fatalf("STOP %+v", stop)
	}
	if err := ht.e.RemoveStop(); err != nil {
		t.Fatal(err)
	}
	// Simulate a new process: a fresh driver value with no in-memory halt/cache state, same data directory.
	fresh := *ht.d
	ht.d = &fresh
	ht.run()
	if got := ht.kept("a"); !slices.Equal(got, span(0, 29)) {
		t.Fatalf("kept %v", got)
	}
	text := ht.text("a")
	if strings.Count(text, "[image](fetched:") != 2 || strings.Count(text, "[image]") != 2 {
		t.Fatalf("archived:\n%s", text)
	}
	if asked["img-25"] != 1 || asked["img-27"] != 2 {
		t.Fatalf("asked %v (want img-25=1 via staging reuse, img-27=2)", asked)
	}
	// The successfully written page releases its staging entries.
	entries, err := os.ReadDir(mediaStagingDir(ht.data))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("staging entry %s survived the committed page", e.Name())
		}
	}
}

// TestHistoryImageStagingReleasedForCrossFiledChat covers the ARK P3 on #26643: a chat listed by the connector
// source but filed under another ArchiveSource (HistoryChat.Source -> plan Chat.FiledAs) stores staging entries
// keyed by FiledAs; the page's commit must remove them under that same key, not the connector's d.source.
func TestHistoryImageStagingReleasedForCrossFiledChat(t *testing.T) {
	msgs := historyConv("a", 12, recentStart(12, time.Hour), time.Hour)
	msgs[5].Type, msgs[5].Media = "IMAGE", []string{"img-cross-5"}
	src := &fakeHistory{info: history.ArchiveSource{ID: testSource, History: true, Media: true},
		chats: []history.HistoryChat{{ID: "a", Kind: "dm", Source: "other-archive"}},
		convs: map[string][]history.SourceMessage{"a": msgs},
		media: func(ref string) (history.Media, error) {
			return history.Media{Mime: "image/png", Data: []byte("png")}, nil
		}}
	ht := newHistoryTest(t, src)
	ht.e.AttachmentDaysBySource = map[string]int{testSource: 3650, "other-archive": 3650}
	ht.d.notify = func(context.Context, string, historyReason) {}
	ht.plan(true, nil)
	ht.run()
	// The cross-filed chat is stored under its FiledAs source id, not the connector's plan source.
	archived := ht.e.text(archiveID("other-archive", "a"))
	if n := strings.Count(archived, "#"); n < 12 {
		t.Fatalf("expected 12 archived messages, text:\n%s", archived)
	}
	if text := archived; strings.Count(text, "[image](fetched:") != 1 {
		t.Fatalf("archived:\n%s", text)
	}
	entries, err := os.ReadDir(mediaStagingDir(ht.data))
	if err != nil {
		if os.IsNotExist(err) {
			return // cache directory never created: nothing to release
		}
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("cross-filed staging entry %s survived the committed page (cleanup key mismatch)", e.Name())
		}
	}
}
