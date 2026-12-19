package kb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func listPoolFiles(t *testing.T, st *Store) []string {
	t.Helper()
	root := filepath.Join(st.Dir, attachmentPoolDir, attachmentByHashDir)
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, p)
		}
		return nil
	})
	slices.Sort(out)
	return out
}

type bytesDownloadSource struct {
	named
	blobs map[string][]byte
	asked []string
}

func (s *bytesDownloadSource) Download(_ context.Context, ref, dst string) error {
	s.asked = append(s.asked, ref)
	data, ok := s.blobs[ref]
	if !ok {
		return os.ErrNotExist
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

func TestAttachmentContentHashDedupAcrossChatsAndDays(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	jpegPayload := append([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, []byte("synthetic-jpeg-body")...)
	sum := sha256.Sum256(jpegPayload)
	wantHash := hex.EncodeToString(sum[:])

	src := &bytesDownloadSource{
		named: "lark",
		blobs: map[string][]byte{
			"media-key-1": jpegPayload,
			"media-key-2": jpegPayload, // different ref, identical content, no extension
		},
	}
	e := &Engine{Store: st, AttachmentDays: 30, TextDays: 365}
	now := time.Now().UTC()
	day1 := now.AddDate(0, 0, -2)
	day2 := now.AddDate(0, 0, -1)

	if n, err := e.Ingest(context.Background(), src, SourceChat{ID: "c1", Name: "Chat 1", Kind: "group"}, []SourceMessage{
		{ID: "m1", At: day1, SenderName: "Alice", Type: "FILE", Media: []string{"media-key-1"}},
	}); err != nil || n != 1 {
		t.Fatalf("ingest chat 1: %d, %v", n, err)
	}
	if n, err := e.Ingest(context.Background(), src, SourceChat{ID: "c2", Name: "Chat 2", Kind: "group"}, []SourceMessage{
		{ID: "m2", At: day2, SenderName: "Bob", Type: "FILE", Media: []string{"media-key-2"}},
	}); err != nil || n != 1 {
		t.Fatalf("ingest chat 2: %d, %v", n, err)
	}

	blobs := listPoolFiles(t, st)
	if len(blobs) != 1 {
		t.Fatalf("expected 1 deduplicated physical blob, got %d: %v", len(blobs), blobs)
	}
	wantRel := "attachments/by-hash/" + wantHash[:2] + "/" + wantHash + ".jpg"
	wantAbs := filepath.Join(st.Dir, filepath.FromSlash(wantRel))
	if blobs[0] != wantAbs {
		t.Fatalf("blob path = %q, want %q", blobs[0], wantAbs)
	}
	for _, cid := range []string{"lark-c1", "lark-c2"} {
		text := st.Since(cid, time.Time{}, 1<<20)
		if !strings.Contains(text, "[附件]("+wantRel+")") {
			t.Fatalf("%s missing content-addressed link %q:\n%s", cid, wantRel, text)
		}
		resolved, ok := st.AttachmentPath(cid, wantRel)
		if !ok || resolved != wantAbs {
			t.Fatalf("AttachmentPath(%s, %q) = (%q, %v), want %q", cid, wantRel, resolved, ok, wantAbs)
		}
	}

	// Legacy chat-local attachment paths continue to resolve, while traversal paths are rejected.
	legacyAbs, ok := st.AttachmentPath("lark-c1", "attachments/2026-01-01/messages/old.png")
	if !ok || legacyAbs != st.path(KindChat, "lark-c1", "attachments", "2026-01-01", "messages", "old.png") {
		t.Fatalf("legacy AttachmentPath = (%q, %v)", legacyAbs, ok)
	}
	for _, bad := range []string{"../meta.json", "/etc/passwd", "attachments/../../meta.json", "attachments/by-hash/../../meta.json"} {
		if p, ok := st.AttachmentPath("lark-c1", bad); ok {
			t.Fatalf("AttachmentPath(%q) should fail, got %q", bad, p)
		}
	}
}

func TestAttachmentMagicByteSniffing(t *testing.T) {
	cases := []struct {
		name   string
		media  string
		typ    string
		header []byte
		want   string
	}{
		{"explicit_jpeg_normalized", "https://example.com/a.JPEG?sig=1", "FILE", []byte("x"), ".jpg"},
		{"explicit_pdf", "doc.pdf", "FILE", []byte("x"), ".pdf"},
		{"magic_jpg", "opaque-ref", "FILE", []byte{0xff, 0xd8, 0xff, 0xe1, 0, 0}, ".jpg"},
		{"magic_png", "opaque-ref", "FILE", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, ".png"},
		{"magic_gif", "opaque-ref", "FILE", []byte("GIF89a\x01\x00"), ".gif"},
		{"magic_webp", "opaque-ref", "FILE", []byte("RIFF\x24\x00\x00\x00WEBP"), ".webp"},
		{"magic_pdf", "opaque-ref", "FILE", []byte("%PDF-1.7\n"), ".pdf"},
		{"magic_mp4", "opaque-ref", "VIDEO", []byte{0, 0, 0, 20, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, ".mp4"},
		{"magic_mov", "opaque-ref", "VIDEO", []byte{0, 0, 0, 20, 'f', 't', 'y', 'p', 'q', 't', ' ', ' '}, ".mov"},
		{"magic_heic", "opaque-ref", "FILE", []byte{0, 0, 0, 20, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c'}, ".heic"},
		{"magic_zip", "opaque-ref", "FILE", []byte{'P', 'K', 0x03, 0x04, 0, 0}, ".zip"},
		{"magic_ogg", "opaque-ref", "AUDIO", []byte("OggS\x00\x02"), ".ogg"},
		{"magic_wav", "opaque-ref", "AUDIO", []byte("RIFF\x24\x00\x00\x00WAVE"), ".wav"},
		{"magic_mp3", "opaque-ref", "AUDIO", []byte("ID3\x03\x00"), ".mp3"},
		{"magic_amr", "opaque-ref", "AUDIO", []byte("#!AMR\n"), ".amr"},
		{"magic_silk", "opaque-ref", "AUDIO", []byte("\x02#!SILK_V3"), ".silk"},
		{"fallback_image_jpg", "opaque-ref", "IMAGE", []byte("dummy"), ".jpg"},
		{"unknown_file_empty", "opaque-ref", "FILE", []byte("unknown-format"), ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := attachmentExt(tc.media, tc.typ, tc.header); got != tc.want {
				t.Errorf("attachmentExt(%q, %q) = %q, want %q", tc.media, tc.typ, got, tc.want)
			}
		})
	}
}

func TestAttachmentPoolMarkAndSweepSharedRetention(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sharedBytes := []byte("%PDF-1.7 shared-report")
	uniqueOldBytes := []byte("%PDF-1.7 unique-old-report")
	src := &bytesDownloadSource{
		named: "lark",
		blobs: map[string][]byte{
			"shared":     sharedBytes,
			"unique-old": uniqueOldBytes,
		},
	}
	e := &Engine{Store: st, AttachmentDays: 60, TextDays: 365}
	now := time.Now().UTC()
	oldDay := now.AddDate(0, 0, -40)
	recentDay := now.AddDate(0, 0, -5)

	// Ingest with 60-day attachment window so the 40-day-old attachments are downloaded.
	if _, err := e.Ingest(context.Background(), src, SourceChat{ID: "old", Name: "Old", Kind: "group"}, []SourceMessage{
		{ID: "m1", At: oldDay, SenderName: "Alice", Type: "FILE", Media: []string{"shared", "unique-old"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ingest(context.Background(), src, SourceChat{ID: "recent", Name: "Recent", Kind: "group"}, []SourceMessage{
		{ID: "m2", At: recentDay, SenderName: "Bob", Type: "FILE", Media: []string{"shared"}},
	}); err != nil {
		t.Fatal(err)
	}
	if blobs := listPoolFiles(t, st); len(blobs) != 2 {
		t.Fatalf("expected 2 blobs before prune, got %v", blobs)
	}

	// Lower attachment retention to 30 days: old chat's unique blob expires, shared blob survives via recent chat.
	e.AttachmentDays = 30
	if removed := e.Prune(now); removed != 1 {
		t.Fatalf("prune at now removed %d, want 1 (unique old blob)", removed)
	}
	blobs := listPoolFiles(t, st)
	if len(blobs) != 1 {
		t.Fatalf("expected shared blob to survive, got %v", blobs)
	}
	if raw, err := os.ReadFile(blobs[0]); err != nil || string(raw) != string(sharedBytes) {
		t.Fatalf("surviving blob = %q, %v", raw, err)
	}

	// Advance 30 days so the recent chat's attachment is now 35 days old (> 30): shared blob is swept too.
	if removed := e.Prune(now.AddDate(0, 0, 30)); removed != 1 {
		t.Fatalf("prune after recent expiry removed %d, want 1 (shared blob)", removed)
	}
	if blobs := listPoolFiles(t, st); len(blobs) != 0 {
		t.Fatalf("expected 0 blobs after all refs expired, got %v", blobs)
	}
}

func TestForgetSourceSweepsUnreferencedPoolBlobs(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shared := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	onlyS1 := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 4, 5, 6}
	s1 := &bytesDownloadSource{named: "src1", blobs: map[string][]byte{"a": shared, "b": onlyS1}}
	s2 := &bytesDownloadSource{named: "src2", blobs: map[string][]byte{"a": shared}}
	e := &Engine{Store: st, AttachmentDays: 30, TextDays: 365}
	at := time.Now().UTC().Add(-time.Hour)

	if _, err := e.Ingest(context.Background(), s1, SourceChat{ID: "c1", Name: "C1", Kind: "group"}, []SourceMessage{
		{ID: "1", At: at, SenderName: "A", Type: "IMAGE", Media: []string{"a", "b"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ingest(context.Background(), s2, SourceChat{ID: "c2", Name: "C2", Kind: "group"}, []SourceMessage{
		{ID: "2", At: at, SenderName: "B", Type: "IMAGE", Media: []string{"a"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(listPoolFiles(t, st)) != 2 {
		t.Fatalf("expected 2 blobs before forget")
	}
	if _, err := e.ForgetSource("src1"); err != nil {
		t.Fatal(err)
	}
	blobs := listPoolFiles(t, st)
	if len(blobs) != 1 {
		t.Fatalf("expected 1 shared blob to remain after forgetting src1, got %v", blobs)
	}
	if raw, err := os.ReadFile(blobs[0]); err != nil || string(raw) != string(shared) {
		t.Fatalf("remaining blob content mismatch: %q, %v", raw, err)
	}
}

func TestPruneTrashTTLExpiresOldBatchesAndKeepsRecent(t *testing.T) {
	e := testEngine(t, nil)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, slug := range []string{"old-proj", "recent-proj"} {
		if _, err := e.Apply(KindProject, slug, Update{Name: slug}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.DeleteProject("old-proj", now.AddDate(0, 0, -31)); err != nil {
		t.Fatal(err)
	}
	recentEntry, err := e.DeleteProject("recent-proj", now.AddDate(0, 0, -5))
	if err != nil {
		t.Fatal(err)
	}
	// Also test an incomplete orphan batch directory lacking trash.json.
	orphanDir := filepath.Join(e.Store.Dir, trashDirName, "orphan-incomplete")
	if err := os.MkdirAll(orphanDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldTime := now.AddDate(0, 0, -40)
	if err := os.Chtimes(orphanDir, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	if removed := e.Prune(now); removed != 2 {
		t.Fatalf("Prune removed %d trash batches, want 2 (old-proj + orphan)", removed)
	}
	trash := e.Trash()
	if len(trash) != 1 || trash[0].ID != recentEntry.ID {
		t.Fatalf("remaining trash = %+v, want only %s", trash, recentEntry.ID)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("orphan trash dir still exists: %v", err)
	}
	// Read-only store never prunes trash.
	ro, err := OpenReadOnly(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if n := ro.PruneTrash(now.AddDate(0, 0, 100), 1); n != 0 {
		t.Fatalf("read-only store pruned %d trash batches", n)
	}
	// Custom shorter TrashDays expires recentEntry once past it.
	e.TrashDays = 3
	if removed := e.PruneTrash(now); removed != 1 {
		t.Fatalf("custom TrashDays=3 removed %d, want 1", removed)
	}
	if len(e.Trash()) != 0 {
		t.Fatalf("trash should be empty after custom TTL prune: %+v", e.Trash())
	}
}

func TestPruneSelectTTLExpiresStaleWindowsAndKeepsActive(t *testing.T) {
	e := testEngine(t, nil)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	stale := mineWindow{
		Source:    "lark",
		Chat:      "stale",
		Before:    []windowMessage{{M: SourceMessage{ID: "m1", At: now.AddDate(0, 0, -20)}}},
		UpdatedAt: now.AddDate(0, 0, -20),
	}
	active := mineWindow{
		Source:    "lark",
		Chat:      "active",
		Before:    []windowMessage{{M: SourceMessage{ID: "m2", At: now.AddDate(0, 0, -2)}}},
		UpdatedAt: now.AddDate(0, 0, -2),
	}
	if err := e.Store.putMineWindow("lark-stale", stale); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.putMineWindow("lark-active", active); err != nil {
		t.Fatal(err)
	}
	// Legacy staging file without UpdatedAt field, whose message timestamp is 20 days old.
	legacyPath := e.Store.mineWindowPath("lark-legacy")
	if err := writeJSON(legacyPath, mineWindow{
		Source: "lark",
		Chat:   "legacy",
		Before: []windowMessage{{M: SourceMessage{ID: "m3", At: now.AddDate(0, 0, -20)}}},
	}); err != nil {
		t.Fatal(err)
	}

	if removed := e.Prune(now); removed != 2 {
		t.Fatalf("Prune removed %d select files, want 2 (stale + legacy)", removed)
	}
	if _, err := os.Stat(e.Store.mineWindowPath("lark-stale")); !os.IsNotExist(err) {
		t.Fatalf("stale select file still exists: %v", err)
	}
	if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy stale select file still exists: %v", err)
	}
	if _, err := os.Stat(e.Store.mineWindowPath("lark-active")); err != nil {
		t.Fatalf("active select file was pruned: %v", err)
	}
	// Custom shorter SelectDays expires active window once older than 1 day.
	e.SelectDays = 1
	if removed := e.PruneSelect(now); removed != 1 {
		t.Fatalf("custom SelectDays=1 removed %d, want 1", removed)
	}
	if _, err := os.Stat(e.Store.mineWindowPath("lark-active")); !os.IsNotExist(err) {
		t.Fatalf("active select file should have expired under SelectDays=1: %v", err)
	}
}

func TestCalibrateChatScorePreventsP1Inflation(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name    string
		chat    Chat
		inImp   string
		inRel   int
		wantImp string
		wantRel int
	}{
		{"passive_group_demoted", Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 72, "P2", 72},
		{"passive_group_direct_mention_stays_p1", Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 85, "P1", 85},
		{"active_group_mid_relevance_demoted", Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 62, "P2", 62},
		{"active_group_high_relevance_stays_p1", Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 78, "P1", 78},
		{"bot_routine_demoted", Chat{Kind: "bot", LastAt: now}, "P1", 65, "P2", 65},
		{"bot_low_noise_p3", Chat{Kind: "bot", LastAt: now}, "P2", 25, "P3", 25},
		{"ended_pr_capped", Chat{Kind: "pr", State: "merged", LastAt: now}, "P0", 90, "P2", 60},
		{"stale_chat_decays", Chat{Kind: "dm", Mine: true, LastAt: now.AddDate(0, 0, -45)}, "P1", 85, "P2", 85},
		{"p3_relevance_clamped", Chat{Kind: "group", LastAt: now}, "P3", 80, "P3", 39},
		{"locked_chat_untouched", Chat{Kind: "group", Mine: false, LastAt: now.AddDate(0, 0, -60), Tagging: Tagging{Locked: true}}, "P0", 95, "P0", 95},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotImp, gotRel := calibrateChatScore(&tc.chat, tc.inImp, tc.inRel, now)
			if gotImp != tc.wantImp || gotRel != tc.wantRel {
				t.Errorf("calibrateChatScore = (%s, %d), want (%s, %d)", gotImp, gotRel, tc.wantImp, tc.wantRel)
			}
		})
	}

	// Distribution sanity check: when an uncalibrated model marks 18/20 diverse chats as P1, calibration keeps
	// P0+P1 selective (<= 35% of the fleet) rather than clustering ~80% of chats at P1.
	fleet := []struct {
		chat Chat
		imp  string
		rel  int
	}{
		{Chat{Kind: "dm", Mine: true, LastAt: now}, "P0", 95},
		{Chat{Kind: "dm", Mine: true, LastAt: now}, "P1", 85},
		{Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 82},
		{Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 75},
		{Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 65},
		{Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 60},
		{Chat{Kind: "group", Mine: true, LastAt: now}, "P1", 55},
		{Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 72},
		{Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 70},
		{Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 68},
		{Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 60},
		{Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 50},
		{Chat{Kind: "group", Mine: false, LastAt: now}, "P1", 40},
		{Chat{Kind: "bot", LastAt: now}, "P1", 70},
		{Chat{Kind: "bot", LastAt: now}, "P1", 50},
		{Chat{Kind: "bot", LastAt: now}, "P2", 20},
		{Chat{Kind: "pr", State: "merged", LastAt: now}, "P1", 85},
		{Chat{Kind: "issue", State: "closed", LastAt: now}, "P1", 80},
		{Chat{Kind: "dm", Mine: true, LastAt: now.AddDate(0, 0, -60)}, "P1", 85},
		{Chat{Kind: "group", Mine: true, LastAt: now.AddDate(0, 0, -45)}, "P1", 80},
	}
	highTier := 0
	for _, item := range fleet {
		imp, _ := calibrateChatScore(&item.chat, item.imp, item.rel, now)
		if imp == "P0" || imp == "P1" {
			highTier++
		}
	}
	if highTier > 6 {
		t.Fatalf("calibrated P0+P1 count = %d/%d, expected <= 6 (<=30%%)", highTier, len(fleet))
	}
}

func TestCompressDerivesGroupOnlyPersonAndTopicScores(t *testing.T) {
	e := testEngine(t, &scriptModel{replies: []string{
		`{"summary":"Active work group","one_line":"Shipping release","importance":"P1","relevance":80,"tags":["release"]}`,
	}})
	st := e.Store
	at := time.Now().UTC().Add(-time.Hour)

	if err := st.PutProject(&Project{Slug: "alpha", Name: "Alpha", Status: "active", Tagging: Tagging{Importance: "P1", Relevance: 80}}); err != nil {
		t.Fatal(err)
	}
	group := &Chat{ID: "lark-grp", Source: "lark", SourceID: "grp", Kind: "group", Name: "Alpha Group", Mine: true,
		People: []string{"lark-u-group", "lark-u-dm", "lark-u-locked"}, Projects: []string{"alpha"}, Created: at, LastAt: at, Pending: 1}
	dm := &Chat{ID: "lark-dm", Source: "lark", SourceID: "dm", Kind: "dm", Name: "DM Contact", Mine: true,
		People: []string{"lark-u-dm"}, Created: at, LastAt: at, Tagging: Tagging{Importance: "P0", Relevance: 92}}
	if err := st.PutChat(group); err != nil {
		t.Fatal(err)
	}
	if err := st.PutChat(dm); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendMessages(group, []Line{{At: at, Sender: "GroupColleague", Text: "Ready for launch"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutPerson(&Person{ID: "lark-u-group", Name: "GroupColleague", Chats: []string{group.ID}, Projects: []string{"alpha"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutPerson(&Person{ID: "lark-u-dm", Name: "DMContact", Chats: []string{group.ID, dm.ID}, Tagging: Tagging{Importance: "P0", Relevance: 92}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutPerson(&Person{ID: "lark-u-locked", Name: "LockedContact", Chats: []string{group.ID}, Tagging: Tagging{Importance: "P3", Relevance: 5, Locked: true}}); err != nil {
		t.Fatal(err)
	}

	if err := e.Compress(context.Background(), group); err != nil {
		t.Fatal(err)
	}

	groupPerson, ok := st.Person("lark-u-group")
	if !ok || groupPerson.Importance == "" || groupPerson.Relevance < 10 || groupPerson.Relevance > 65 || groupPerson.TaggedAt.IsZero() {
		t.Fatalf("group-only person score not derived: %+v", groupPerson)
	}
	dmPerson, _ := st.Person("lark-u-dm")
	if dmPerson.Importance != "P0" || dmPerson.Relevance != 92 {
		t.Fatalf("DM person score should not be overwritten by group compression: %+v", dmPerson)
	}
	lockedPerson, _ := st.Person("lark-u-locked")
	if lockedPerson.Importance != "P3" || lockedPerson.Relevance != 5 {
		t.Fatalf("locked person should stay untouched: %+v", lockedPerson)
	}

	// Topics written via writeTopic receive a derived non-zero importance/relevance and TaggedAt.
	topic := &Topic{Slug: "release-runbook", Name: "Release Runbook", Note: "Rollout steps"}
	pts := topicFile{
		Next: 3,
		Points: []TopicPoint{
			{ID: "p1", Kind: "practice", Text: "Run canary first", Sources: []TopicSource{{Kind: KindProject, ID: "alpha", Day: "2026-12-01"}}},
			{ID: "p2", Kind: "pitfall", Text: "Verify schema migration", Sources: []TopicSource{{Kind: KindChat, ID: group.ID, Day: "2026-12-01"}}},
		},
	}
	st.topicMu.Lock()
	err := st.writeTopic(topic, pts, at)
	st.topicMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	gotTopic, ok := st.Topic("release-runbook")
	if !ok || gotTopic.Importance == "" || gotTopic.Relevance == 0 || gotTopic.TaggedAt.IsZero() {
		t.Fatalf("topic score not derived: %+v", gotTopic)
	}

	// Pre-existing unscored topic on disk also receives a derived display score in Engine.List(KindTopic, "").
	legacyTopic := &Topic{Slug: "legacy-topic", Name: "Legacy Topic", Points: 3, Projects: []string{"alpha"}, Updated: at}
	if err := st.putEntity(KindTopic, legacyTopic.Slug, legacyTopic, &legacyTopic.Tagging, false); err != nil {
		t.Fatal(err)
	}
	entries := e.List(KindTopic, "")
	for _, entry := range entries {
		if entry.Relevance == 0 || entry.Importance == "" {
			t.Fatalf("topic list entry has unscored zero relevance: %+v", entry)
		}
	}
}

func TestCatalogIndexZeroDeadLinksAcrossMergeDeleteRestore(t *testing.T) {
	e := testEngine(t, nil)
	st := e.Store
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	for _, slug := range []string{"alpha", "beta", "gamma"} {
		if _, err := e.Apply(KindProject, slug, Update{Name: strings.ToUpper(slug), Status: "active", Summary: "# " + slug + "\n\nSummary"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Apply(KindProject, "noise", Update{Name: "Noise", Status: "ignored"}); err != nil {
		t.Fatal(err)
	}
	st.topicMu.Lock()
	err := st.writeTopic(&Topic{Slug: "ops-guide", Name: "Ops Guide", Note: "Checklist"}, topicFile{
		Next:   2,
		Points: []TopicPoint{{ID: "p1", Kind: "practice", Text: "Always check logs", Sources: []TopicSource{{Kind: KindProject, ID: "alpha", Day: "2026-12-01"}}}},
	}, now)
	st.topicMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}

	changed, err := e.WriteIndex()
	if err != nil || !changed {
		t.Fatalf("initial WriteIndex: changed=%v err=%v", changed, err)
	}
	if dead, err := e.VerifyIndex(); err != nil || len(dead) != 0 {
		t.Fatalf("initial VerifyIndex: dead=%v err=%v", dead, err)
	}
	// Idempotent rewrite reports changed=false.
	if changed, err := e.WriteIndex(); err != nil || changed {
		t.Fatalf("second WriteIndex: changed=%v err=%v", changed, err)
	}
	raw, _ := os.ReadFile(filepath.Join(st.Dir, IndexFile))
	if strings.Contains(string(raw), "projects/noise/") {
		t.Fatalf("ignored project should not appear in INDEX.md:\n%s", raw)
	}
	if !strings.Contains(string(raw), "topics/ops-guide/summary.md") {
		t.Fatalf("live topic missing from INDEX.md:\n%s", raw)
	}

	// Merge beta into alpha: INDEX.md updates automatically and has zero dead links.
	if _, err := e.Apply(KindProject, "beta", Update{MergeInto: "alpha"}); err != nil {
		t.Fatal(err)
	}
	if dead, err := e.VerifyIndex(); err != nil || len(dead) != 0 {
		t.Fatalf("VerifyIndex after merge: dead=%v err=%v", dead, err)
	}
	raw, _ = os.ReadFile(filepath.Join(st.Dir, IndexFile))
	if strings.Contains(string(raw), "projects/beta/") {
		t.Fatalf("merged project beta still linked in INDEX.md:\n%s", raw)
	}

	// Delete gamma: INDEX.md updates automatically and drops gamma.
	entry, err := e.DeleteProject("gamma", now)
	if err != nil {
		t.Fatal(err)
	}
	if dead, err := e.VerifyIndex(); err != nil || len(dead) != 0 {
		t.Fatalf("VerifyIndex after delete: dead=%v err=%v", dead, err)
	}
	raw, _ = os.ReadFile(filepath.Join(st.Dir, IndexFile))
	if strings.Contains(string(raw), "projects/gamma/") {
		t.Fatalf("deleted project gamma still linked in INDEX.md:\n%s", raw)
	}

	// Restore gamma: INDEX.md updates automatically and restores gamma cleanly.
	if _, err := e.RestoreProject(entry.ID); err != nil {
		t.Fatal(err)
	}
	if dead, err := e.VerifyIndex(); err != nil || len(dead) != 0 {
		t.Fatalf("VerifyIndex after restore: dead=%v err=%v", dead, err)
	}
	raw, _ = os.ReadFile(filepath.Join(st.Dir, IndexFile))
	if !strings.Contains(string(raw), "projects/gamma/summary.md") {
		t.Fatalf("restored project gamma missing from INDEX.md:\n%s", raw)
	}

	// Hand-corrupted INDEX.md with missing, merged, ignored, and escaping links is flagged by VerifyIndex and repaired by WriteIndex.
	corrupt := strings.Join([]string{
		"# Manual Index",
		"- [Gone](projects/nonexistent/summary.md)",
		"- [Merged](projects/beta/meta.json)",
		"- [Ignored](projects/noise/meta.json)",
		"- [Escape](../outside.md)",
		"- [Live](projects/alpha/summary.md)",
	}, "\n")
	if err := os.WriteFile(filepath.Join(st.Dir, IndexFile), []byte(corrupt), 0o600); err != nil {
		t.Fatal(err)
	}
	dead, err := e.VerifyIndex()
	if err != nil {
		t.Fatal(err)
	}
	wantDead := []string{"../outside.md", "projects/beta/meta.json", "projects/noise/meta.json", "projects/nonexistent/summary.md"}
	if !slices.Equal(dead, wantDead) {
		t.Fatalf("VerifyIndex(corrupt) = %v, want %v", dead, wantDead)
	}
	if changed, err := e.WriteIndex(); err != nil || !changed {
		t.Fatalf("repair WriteIndex: changed=%v err=%v", changed, err)
	}
	if dead, err := e.VerifyIndex(); err != nil || len(dead) != 0 {
		t.Fatalf("VerifyIndex after repair: dead=%v err=%v", dead, err)
	}

	// OrphanChatDirs detects chat directories lacking meta.json while skipping valid chats.
	if err := st.PutChat(&Chat{ID: "lark-valid", Name: "Valid"}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(st.Dir, KindChat, "lark-orphan"), 0o700); err != nil {
		t.Fatal(err)
	}
	if orphans := st.OrphanChatDirs(); !slices.Equal(orphans, []string{"lark-orphan"}) {
		t.Fatalf("OrphanChatDirs = %v, want [lark-orphan]", orphans)
	}
}
