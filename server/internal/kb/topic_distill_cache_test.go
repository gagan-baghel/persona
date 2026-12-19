package kb

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const distillTestSummary = "Scope for the release"

func distillTestEngine(t testing.TB) *Engine {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &Engine{Store: s}
}

func seedDistillChat(t testing.TB, s *Store, c *Chat, summary string, mark *topicMark) {
	t.Helper()
	if err := s.PutChat(c); err != nil {
		t.Fatal(err)
	}
	if summary != "" {
		if err := writeFile(s.path(KindChat, c.ID, "summary.md"), []byte(summary)); err != nil {
			t.Fatal(err)
		}
	}
	if mark != nil {
		if err := writeJSON(s.path(KindChat, c.ID, topicMarkFile), mark); err != nil {
			t.Fatal(err)
		}
	}
}

func seedDistillProject(t testing.TB, s *Store, p *Project, lines int, mtime time.Time) int64 {
	t.Helper()
	if err := s.PutProject(p); err != nil {
		t.Fatal(err)
	}
	if lines == 0 {
		return 0
	}
	log := logHeader(s.Zone()) + strings.Repeat("- 2025-01-01 10:00 · Notes · Release update\n", lines)
	path := s.path(KindProject, p.Slug, "log.md")
	if err := writeFile(path, []byte(log)); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return int64(len(log))
}

func requireDistillSources(t *testing.T, e *Engine, now time.Time, want ...distillSource) {
	t.Helper()
	if got := e.dueForDistill(now); !slices.Equal(got, want) {
		t.Fatalf("dueForDistill = %+v, want %+v", got, want)
	}
}

func TestDueForDistillMatchesLegacyOrder(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-24 * time.Hour)
	changed := topicMark{At: old, Summary: summaryHash("Previous scope")}
	unchanged := topicMark{At: old, Summary: summaryHash(distillTestSummary)}
	for _, x := range []struct {
		id, kind, importance, summary string
		relevance                     int
		mark                          *topicMark
	}{
		{"chat-bot", "bot", "P1", distillTestSummary, 55, nil},
		{"chat-changed", "group", "P2", distillTestSummary, 55, &changed},
		{"chat-empty", "group", "P1", " \t\n", 55, &changed},
		{"chat-first", "group", "P1", distillTestSummary, 80, nil},
		{"chat-missing-summary", "group", "P1", "", 55, &changed},
		{"chat-low-importance", "group", "P3", distillTestSummary, 55, nil},
		{"chat-recent", "group", "P1", distillTestSummary, 55, &topicMark{At: now.Add(-distillChatEvery + time.Second)}},
		{"chat-unchanged", "group", "P1", " \t" + distillTestSummary + "\n", 55, &unchanged},
	} {
		seedDistillChat(t, s, &Chat{ID: x.id, Name: x.id, Kind: x.kind,
			Tagging: Tagging{Importance: x.importance, Relevance: x.relevance}}, x.summary, x.mark)
	}
	for _, x := range []struct {
		slug, status string
		lines        int
		mtime        time.Time
		mark         *topicMark
	}{
		{"project-batch", "active", 1 + distillBatch, now, &topicMark{Lines: 1, At: old}},
		{"project-first", "active", 1, now, nil},
		{"project-ignored", "ignored", 3, old, nil},
		{"project-merged", "merged", 3, old, nil},
		{"project-missing-log", "active", 0, now, nil},
		{"project-quiet", "active", 2, now.Add(-distillQuiet), &topicMark{Lines: 1, At: old}},
		{"project-recent", "active", 2, now, &topicMark{Lines: 1, At: old}},
		{"project-shorter", "active", 1, old, &topicMark{Lines: 2, At: old}},
		{"project-unchanged", "active", 2, old, &topicMark{Lines: 2, At: old}},
	} {
		size := seedDistillProject(t, s, &Project{Slug: x.slug, Name: x.slug, Status: x.status,
			Tagging: Tagging{Relevance: 55}}, x.lines, x.mtime)
		if x.mark != nil {
			if x.slug == "project-unchanged" {
				x.mark.Size = size
			}
			if err := writeJSON(s.path(KindProject, x.slug, topicMarkFile), x.mark); err != nil {
				t.Fatal(err)
			}
		}
	}

	want := []distillSource{
		{KindChat, "chat-first", 80},
		{KindProject, "project-batch", 55},
		{KindProject, "project-first", 55},
		{KindProject, "project-quiet", 55},
		{KindChat, "chat-changed", 55},
	}
	requireDistillSources(t, e, now, want...)
	requireDistillSources(t, e, now, want...)
	requireDistillSources(t, e, now.Add(time.Second), append(want, distillSource{KindChat, "chat-recent", 55})...)
}

func TestDueForDistillReusesUnchangedFiles(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Now().UTC()
	old := now.Add(-24 * time.Hour)
	seedDistillChat(t, s, &Chat{ID: "stable", Kind: "group"}, distillTestSummary,
		&topicMark{At: old, Summary: summaryHash(distillTestSummary)})
	seedDistillChat(t, s, &Chat{ID: "cooling", Kind: "group"}, distillTestSummary, &topicMark{At: now})
	size := seedDistillProject(t, s, &Project{Slug: "stable", Name: "Stable"}, 1, old)
	if err := writeJSON(s.path(KindProject, "stable", topicMarkFile), topicMark{At: old, Lines: 1, Size: size}); err != nil {
		t.Fatal(err)
	}

	requireDistillSources(t, e, now)
	if marks, summaries := s.topicMarks.reads, s.distillHashes.reads; marks != 3 || summaries != 1 {
		t.Fatalf("cold reads = %d marks, %d summaries, want 3 marks, 1 summary", marks, summaries)
	}
	requireDistillSources(t, e, now)
	if marks, summaries := s.topicMarks.reads, s.distillHashes.reads; marks != 3 || summaries != 1 {
		t.Fatalf("warm scan opened files again: %d mark and %d summary reads total", marks, summaries)
	}
}

// Syntax errors leave a zero mark. Type errors can leave enough decoded fields to skip an unchanged chat.
func TestDueForDistillCachesDamagedMarks(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC)
	old := now.Add(-24 * time.Hour)
	for _, fixture := range []struct{ id, raw string }{
		{"syntax-error", "{"},
		{"type-error", fmt.Sprintf(`{"lines":"x","summary":%q,"at":%q}`,
			summaryHash(distillTestSummary), old.Format(time.RFC3339))},
	} {
		seedDistillChat(t, s, &Chat{ID: fixture.id, Kind: "group"}, distillTestSummary, nil)
		if err := writeFile(s.path(KindChat, fixture.id, topicMarkFile), []byte(fixture.raw)); err != nil {
			t.Fatal(err)
		}
	}
	want := distillSource{KindChat, "syntax-error", 0}
	requireDistillSources(t, e, now, want)
	if got := s.topicMarks.reads; got != 2 {
		t.Fatalf("cold scan read %d marks, want 2", got)
	}
	requireDistillSources(t, e, now, want)
	if got := s.topicMarks.reads; got != 2 {
		t.Fatalf("warm scan brought mark reads to %d, want 2", got)
	}
}

func TestDueForDistillSeesExternalSummaryAndMarkChanges(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Now().UTC().Truncate(time.Second)
	old := now.Add(-24 * time.Hour)
	c := &Chat{ID: "chat", Kind: "group"}
	seedDistillChat(t, s, c, "First summary", &topicMark{At: old, Summary: summaryHash("First summary")})
	path := s.path(KindChat, c.ID, "summary.md")
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	markPath := s.path(KindChat, c.ID, topicMarkFile)
	if err := os.Chtimes(markPath, old, old); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	if err := os.WriteFile(path, []byte("Other summary"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now, distillSource{KindChat, c.ID, 0})

	other := &Store{Dir: s.Dir}
	if err := other.putTopicMark(KindChat, c.ID, topicMark{At: now, Summary: summaryHash("Other summary")}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(markPath, now, now); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
}

// A replacement of the same size, mtime and mode must be detected by its inode.
func TestDistillSummaryCacheSeesInodeOnlyReplacement(t *testing.T) {
	s := distillTestEngine(t).Store
	const id = "chat"
	path := s.path(KindChat, id, "summary.md")
	if err := writeFile(path, []byte("First summary")); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	inode := fileInode(before)
	if inode == 0 {
		t.Skip("file stats do not report an inode on this platform")
	}
	if got := s.distillSummaryHash(id); got != summaryHash("First summary") {
		t.Fatalf("initial hash = %q", got)
	}
	if err := writeFile(path, []byte("Other summary")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fileInode(after) == inode || after.Size() != before.Size() || after.Mode() != before.Mode() ||
		!after.ModTime().Equal(before.ModTime()) {
		t.Fatal("replacement must change only the inode among the stamp fields")
	}
	if got, want := s.distillSummaryHash(id), summaryHash("Other summary"); got != want || s.distillHashes.reads != 2 {
		t.Fatalf("hash after replacement = %q, want %q, reads = %d, want 2", got, want, s.distillHashes.reads)
	}
}

// A file opened after a swap must be cached under the stamp of the file that was actually read.
func TestDistillSummaryCacheStampsTheOpenedFile(t *testing.T) {
	s := distillTestEngine(t).Store
	const id = "chat"
	path := s.path(KindChat, id, "summary.md")
	at := time.Date(2025, 1, 1, 12, 0, 0, 0, time.UTC)
	if err := writeFile(path, []byte("First summary")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
	swapped := false
	s.distillHashes.beforeOpen = func(openPath string) {
		if openPath != path || swapped {
			return
		}
		swapped = true
		if err := writeFile(path, []byte("Other summary")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at.Add(time.Minute), at.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	want := summaryHash("Other summary")
	if got := s.distillSummaryHash(id); !swapped || got != want {
		t.Fatalf("hash after swap = %q, want %q, swapped = %t", got, want, swapped)
	}
	if got := s.distillSummaryHash(id); got != want || s.distillHashes.reads != 1 {
		t.Fatalf("warm hash = %q, want %q, reads = %d, want 1", got, want, s.distillHashes.reads)
	}
}

// chmod must invalidate the mark. The read can still succeed for a process that can bypass file permissions.
func TestTopicMarkCacheSeesPermissionChanges(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod on Windows does not change read permissions")
	}
	s := distillTestEngine(t).Store
	const id = "chat"
	path := s.path(KindChat, id, topicMarkFile)
	mark := topicMark{Lines: 3}
	if err := writeJSON(path, mark); err != nil {
		t.Fatal(err)
	}
	if got := s.topicMark(KindChat, id); got != mark || s.topicMarks.reads != 1 {
		t.Fatalf("initial mark = %+v, reads = %d", got, s.topicMarks.reads)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if stampOf(before) != stampOf(after) || before.Mode() == after.Mode() {
		t.Fatal("chmod must change only the mode among the stamp fields")
	}
	want := mark
	if _, err := os.ReadFile(path); errors.Is(err, os.ErrPermission) {
		want = topicMark{}
	} else if err != nil {
		t.Fatal(err)
	}
	if got := s.topicMark(KindChat, id); got != want || s.topicMarks.reads != 2 {
		t.Fatalf("mark after chmod = %+v, want %+v, reads = %d, want 2", got, want, s.topicMarks.reads)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := s.topicMark(KindChat, id); got != mark || s.topicMarks.reads != 3 {
		t.Fatalf("mark after restoring permissions = %+v, want %+v, reads = %d, want 3", got, mark, s.topicMarks.reads)
	}
}

// A size mismatch alone neither makes a project due nor makes warm scans reopen its timeline.
func TestDueForDistillCachesProjectTimelineLineCounts(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	p := &Project{Slug: "project", Name: "Project"}
	size := seedDistillProject(t, s, p, 1, old)
	if err := writeJSON(s.path(KindProject, p.Slug, topicMarkFile), topicMark{Lines: 1, Size: size, At: old}); err != nil {
		t.Fatal(err)
	}
	path := s.path(KindProject, p.Slug, "log.md")
	log, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const extra = " 2025-01-02 10:00 · Notes · Follow-up"
	writeAt(t, path, []byte(string(log)+"#"+extra), old)
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 1 {
		t.Fatalf("cold scan read %d timelines, want 1", got)
	}
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 1 {
		t.Fatalf("warm scan brought timeline reads to %d, want 1", got)
	}

	// An edit of equal length changes the extra line into a timeline entry, even without a final newline.
	writeAt(t, path, []byte(string(log)+"-"+extra), old.Add(time.Minute))
	want := distillSource{KindProject, p.Slug, 0}
	requireDistillSources(t, e, now, want)
	requireDistillSources(t, e, now, want)
	if got := s.distillLogCounts.reads; got != 2 {
		t.Fatalf("scans after editing brought timeline reads to %d, want 2", got)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	if len(s.distillLogCounts.entries) != 0 {
		t.Fatal("the missing timeline still has a cached count")
	}
}

// Reloading the same named zone lets the scan reuse the cached timeline count.
func TestDueForDistillReusesTimelineCountAfterZoneReload(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	const zoneName = "Asia/Shanghai"
	first, err := time.LoadLocation(zoneName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Rezone(first); err != nil {
		t.Fatal(err)
	}
	p := &Project{Slug: "project", Name: "Project"}
	size := seedDistillProject(t, s, p, 1, old)
	mark := topicMark{Lines: 1, Size: size - 1, At: old}
	if err := writeJSON(s.path(KindProject, p.Slug, topicMarkFile), mark); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 1 {
		t.Fatalf("cold scan read %d timelines, want 1", got)
	}

	second, err := time.LoadLocation(zoneName)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("expected separate locations for the same named zone")
	}
	if _, err := s.Rezone(second); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 1 {
		t.Fatalf("scan after reloading the zone brought timeline reads to %d, want 1", got)
	}
}

// A zone change must retry timeline settlement even if the file itself has yet to change.
func TestDueForDistillResettlesTimelineAfterZoneChange(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	if _, err := s.Rezone(time.UTC); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC)
	p := &Project{Slug: "project", Name: "Project"}
	seedDistillProject(t, s, p, 1, now)
	if err := writeJSON(s.path(KindProject, p.Slug, topicMarkFile), topicMark{Lines: 1, At: now}); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	zone := time.FixedZone("UTC+01", 60*60)
	// Rezone sets the new zone before moving files. Simulate a rezone that left this log in the old zone.
	s.mu.Lock()
	s.zone = zone
	s.mu.Unlock()
	requireDistillSources(t, e, now)
	raw, err := os.ReadFile(s.path(KindProject, p.Slug, "log.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(raw), logHeader(zone)) {
		t.Fatalf("timeline was not moved to the new zone: %q", raw)
	}
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 2 {
		t.Fatalf("timeline reads after settling into the new zone = %d, want 2", got)
	}
}

// Switching from Local to a fixed zone of the same name must still add the zone name to the timeline header.
func TestDueForDistillResettlesTimelineAfterSameNameZoneChange(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	p := &Project{Slug: "project", Name: "Project"}
	size := seedDistillProject(t, s, p, 1, old)
	mark := topicMark{Lines: 1, Size: size - 1, At: old}
	if err := writeJSON(s.path(KindProject, p.Slug, topicMarkFile), mark); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 1 {
		t.Fatalf("cold scan read %d timelines, want 1", got)
	}

	zone := time.FixedZone(time.Local.String(), 60*60)
	s.mu.Lock()
	s.zone = zone
	s.mu.Unlock()
	requireDistillSources(t, e, now)
	if got := s.distillLogCounts.reads; got != 2 {
		t.Errorf("scan after switching zones brought timeline reads to %d, want 2", got)
	}
	raw, err := os.ReadFile(s.path(KindProject, p.Slug, "log.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := logHeader(zone); !strings.HasPrefix(string(raw), want) {
		t.Errorf("timeline = %q, want header %q", raw, want)
	}
}

// The settling scan uses the original mtime, and the next scan uses the rewritten file's mtime.
func TestDueForDistillUsesTimelineMtimeBeforeSettlement(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	if _, err := s.Rezone(time.UTC); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2025, 1, 2, 12, 0, 0, 0, time.UTC)
	old := now.Add(-time.Hour)
	p := &Project{Slug: "project", Name: "Project"}
	seedDistillProject(t, s, p, 2, old)
	if err := writeJSON(s.path(KindProject, p.Slug, topicMarkFile), topicMark{Lines: 1, At: old}); err != nil {
		t.Fatal(err)
	}
	// Leave the old log for the scan to settle so it observes both mtimes across the two passes.
	s.mu.Lock()
	s.zone = time.FixedZone("UTC+01", 60*60)
	s.mu.Unlock()
	requireDistillSources(t, e, now, distillSource{KindProject, p.Slug, 0})
	requireDistillSources(t, e, now)
}

func TestTopicMarkCacheWritesThroughOnlyOnSuccess(t *testing.T) {
	s := distillTestEngine(t).Store
	key := distillSourceKey{KindChat, "chat"}
	now := time.Now()
	want := topicMark{At: now, Summary: summaryHash(distillTestSummary)}
	if err := s.putTopicMark(key.kind, key.id, topicMark{At: now.Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := s.putTopicMark(key.kind, key.id, want); err != nil {
		t.Fatal(err)
	}
	entry, ok := s.topicMarks.entries[key]
	if !ok || !entry.value.At.Equal(want.At) || entry.value.Summary != want.Summary {
		t.Fatalf("write-through entry = %+v, present = %t", entry, ok)
	}
	reads := s.topicMarks.reads
	if got := s.topicMark(key.kind, key.id); got != entry.value || s.topicMarks.reads != reads {
		t.Fatalf("mark after successful write = %+v, want cache hit for %+v", got, entry.value)
	}

	path := s.path(key.kind, key.id, topicMarkFile)
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.putTopicMark(key.kind, key.id, topicMark{}); err == nil {
		t.Fatal("overwriting a directory with a mark succeeded")
	}
	if got := s.topicMarks.entries[key]; got != entry || s.topicMarks.reads != reads {
		t.Fatalf("failed write changed the cache from %+v to %+v", entry, got)
	}
}

func TestDueForDistillDropsDeletedSourceEntries(t *testing.T) {
	e := distillTestEngine(t)
	s := e.Store
	now := time.Now().UTC()
	chat := &Chat{ID: "chat", Name: "Chat", Kind: "group"}
	mark := topicMark{At: now.Add(-24 * time.Hour), Summary: summaryHash(distillTestSummary)}
	seedDistillChat(t, s, chat, distillTestSummary, &mark)
	project := &Project{Slug: "project", Name: "Project"}
	seedDistillProject(t, s, project, 1, now)
	if err := writeJSON(s.path(KindProject, project.Slug, topicMarkFile), topicMark{Lines: 1, At: now}); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	key := distillSourceKey{KindChat, chat.ID}
	if len(s.topicMarks.entries) != 2 || len(s.distillHashes.entries) != 1 || len(s.distillLogCounts.entries) != 1 {
		t.Fatal("the sources did not populate all three caches")
	}
	if err := os.RemoveAll(s.path(key.kind, key.id)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(s.path(KindProject, project.Slug)); err != nil {
		t.Fatal(err)
	}
	requireDistillSources(t, e, now)
	if len(s.topicMarks.entries) != 0 || len(s.distillHashes.entries) != 0 || len(s.distillLogCounts.entries) != 0 {
		t.Fatal("the deleted sources still have cached values")
	}
	seedDistillChat(t, s, &Chat{ID: chat.ID, Name: chat.Name, Kind: chat.Kind}, distillTestSummary, nil)
	requireDistillSources(t, e, now, distillSource{key.kind, key.id, 0})
}

func BenchmarkDueForDistillUnchanged(b *testing.B) {
	e := distillTestEngine(b)
	s := e.Store
	now := time.Now().UTC()
	old := now.Add(-24 * time.Hour)
	for i := range 500 {
		id := fmt.Sprintf("chat-%03d", i)
		summary := strings.Repeat("A release update for "+id+".\n", 100)
		at := old
		if i%2 == 0 {
			at = now.Add(-time.Hour)
		}
		seedDistillChat(b, s, &Chat{ID: id, Name: id, Kind: "group"}, summary,
			&topicMark{At: at, Summary: summaryHash(strings.TrimSpace(summary))})
	}
	for i := range 50 {
		id := fmt.Sprintf("project-%03d", i)
		size := seedDistillProject(b, s, &Project{Slug: id, Name: id}, 8, old)
		if err := writeJSON(s.path(KindProject, id, topicMarkFile), topicMark{At: old, Lines: 8, Size: size}); err != nil {
			b.Fatal(err)
		}
	}
	if got := e.dueForDistill(now); len(got) != 0 {
		b.Fatalf("unexpected due sources: %+v", got)
	}
	b.ReportAllocs()
	for b.Loop() {
		e.dueForDistill(now)
	}
}
