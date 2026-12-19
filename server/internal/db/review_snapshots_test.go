package db

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReviewSnapshotStructsOmitSecretsFromJSON(t *testing.T) {
	now := time.Now().UTC()
	snap := ReviewSnapshot{
		ID:           "rev-1",
		TokenHash:    strings.Repeat("a", 64),
		TokenPreview: "abcd…wxyz",
		Title:        "Doc",
		PasscodeHash: "$argon2id$secret",
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, strings.Repeat("a", 64)) || strings.Contains(s, "$argon2id$secret") {
		t.Fatalf("ReviewSnapshot leaked secret fields in JSON: %s", s)
	}

	comment := ReviewComment{
		ID:         "c-1",
		SnapshotID: "rev-1",
		ReviewerID: "r-1",
		SectionKey: "sec-1",
		AuthorName: "Alice",
		Body:       "Looks good",
		IPHash:     strings.Repeat("b", 64),
		CreatedAt:  now,
	}
	cb, err := json.Marshal(comment)
	if err != nil {
		t.Fatal(err)
	}
	cs := string(cb)
	if strings.Contains(cs, strings.Repeat("b", 64)) || strings.Contains(cs, "r-1") || strings.Contains(cs, "rev-1") {
		t.Fatalf("ReviewComment leaked private fields in JSON: %s", cs)
	}
	for _, omitted := range []string{"quote_text", "quote_prefix", "quote_suffix", "quote_start", "quote_end", "invite_id", "invite_label"} {
		if strings.Contains(cs, omitted) {
			t.Fatalf("expected %s to be omitted when empty/nil, got %s", omitted, cs)
		}
	}

	qStart, qEnd := 0, 12
	quoted := ReviewComment{
		ID:          "c-2",
		SnapshotID:  "rev-1",
		ReviewerID:  "r-1",
		SectionKey:  "sec-1",
		AuthorName:  "Alice",
		QuoteText:   "hello world",
		QuotePrefix: "before ",
		QuoteSuffix: " after",
		QuoteStart:  &qStart,
		QuoteEnd:    &qEnd,
		InviteID:    "inv-1",
		InviteLabel: "QA Lead",
		Body:        "Check phrasing",
		IPHash:      strings.Repeat("b", 64),
		CreatedAt:   now,
	}
	qb, err := json.Marshal(quoted)
	if err != nil {
		t.Fatal(err)
	}
	qs := string(qb)
	for _, present := range []string{`"quote_text":"hello world"`, `"quote_prefix":"before "`, `"quote_suffix":" after"`, `"quote_start":0`, `"quote_end":12`, `"invite_id":"inv-1"`, `"invite_label":"QA Lead"`} {
		if !strings.Contains(qs, present) {
			t.Fatalf("expected %s in JSON, got %s", present, qs)
		}
	}

	inv := ReviewSnapshotInvite{
		ID:             "inv-1",
		SnapshotID:     "rev-1",
		ReviewerLabel:  "Design",
		BypassPasscode: true,
		CreatedAt:      now,
	}
	ib, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	is := string(ib)
	for _, omitted := range []string{"expires_at", "revoked_at", "last_used_at"} {
		if strings.Contains(is, omitted) {
			t.Fatalf("expected %s omitted from ReviewSnapshotInvite JSON when nil, got %s", omitted, is)
		}
	}
}

func TestReviewSnapshotsPR2MigrationIntegrity(t *testing.T) {
	entries, err := fs.ReadDir(migrations, "migrations/hub")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	const baseName = "20261204091445_review_snapshots.sql"
	const pr2Name = "20261204101500_review_snapshots_pr2.sql"
	baseIdx := slices.Index(names, baseName)
	pr2Idx := slices.Index(names, pr2Name)
	if baseIdx < 0 || pr2Idx < 0 {
		t.Fatalf("expected both %s (%d) and %s (%d) in hub migrations", baseName, baseIdx, pr2Name, pr2Idx)
	}
	if pr2Idx <= baseIdx {
		t.Fatalf("expected %s after %s in sorted order", pr2Name, baseName)
	}

	raw, err := fs.ReadFile(migrations, "migrations/hub/"+pr2Name)
	if err != nil {
		t.Fatal(err)
	}
	sqlText := string(raw)
	for _, want := range []string{
		"ALTER TABLE review_comments",
		"ADD COLUMN IF NOT EXISTS quote_text text NOT NULL DEFAULT '' CHECK (octet_length(quote_text) <= 4096)",
		"ADD COLUMN IF NOT EXISTS quote_prefix text NOT NULL DEFAULT '' CHECK (octet_length(quote_prefix) <= 1024)",
		"ADD COLUMN IF NOT EXISTS quote_suffix text NOT NULL DEFAULT '' CHECK (octet_length(quote_suffix) <= 1024)",
		"ADD COLUMN IF NOT EXISTS quote_start integer",
		"ADD COLUMN IF NOT EXISTS quote_end integer",
		"ADD COLUMN IF NOT EXISTS invite_id text NOT NULL DEFAULT ''",
		"ADD COLUMN IF NOT EXISTS invite_label text NOT NULL DEFAULT '' CHECK (length(invite_label) <= 40)",
		"ADD COLUMN IF NOT EXISTS digested_at timestamptz",
		"CREATE INDEX IF NOT EXISTS review_comments_undigested",
		"WHERE digested_at IS NULL",
		"CREATE TABLE IF NOT EXISTS review_snapshot_invites",
		"snapshot_id text NOT NULL REFERENCES review_snapshots(id) ON DELETE CASCADE",
		"reviewer_label text NOT NULL CHECK (length(reviewer_label) BETWEEN 1 AND 40)",
		"bypass_passcode boolean NOT NULL DEFAULT true",
		"CREATE INDEX IF NOT EXISTS review_snapshot_invites_snapshot",
	} {
		if !strings.Contains(sqlText, want) {
			t.Fatalf("migration %s missing %q", pr2Name, want)
		}
	}
	if strings.Count(sqlText, "(") != strings.Count(sqlText, ")") {
		t.Fatalf("migration %s has unbalanced parentheses", pr2Name)
	}

	const centerName = "20261205160000_review_center_foundation.sql"
	centerIdx := slices.Index(names, centerName)
	if centerIdx <= pr2Idx {
		t.Fatalf("expected %s after %s in sorted order", centerName, pr2Name)
	}
	centerRaw, err := fs.ReadFile(migrations, "migrations/hub/"+centerName)
	if err != nil {
		t.Fatal(err)
	}
	centerSQL := string(centerRaw)
	for _, want := range []string{
		"ADD COLUMN IF NOT EXISTS supersedes_snapshot_id",
		"ALTER COLUMN reviewer_id DROP NOT NULL",
		"ADD COLUMN IF NOT EXISTS author_role",
		"ADD COLUMN IF NOT EXISTS visibility",
		"ADD COLUMN IF NOT EXISTS section_label",
		"ADD COLUMN IF NOT EXISTS resolution_status",
		"CREATE TABLE IF NOT EXISTS review_comment_events",
	} {
		if !strings.Contains(centerSQL, want) {
			t.Fatalf("migration %s missing %q", centerName, want)
		}
	}
	if strings.Count(centerSQL, "(") != strings.Count(centerSQL, ")") {
		t.Fatalf("migration %s has unbalanced parentheses", centerName)
	}
}

func TestReviewDigestHelpers(t *testing.T) {
	if got := normalizeReviewDigestLimit(0); got != defaultReviewDigestLimit {
		t.Fatalf("normalizeReviewDigestLimit(0) = %d, want %d", got, defaultReviewDigestLimit)
	}
	if got := normalizeReviewDigestLimit(-5); got != defaultReviewDigestLimit {
		t.Fatalf("normalizeReviewDigestLimit(-5) = %d, want %d", got, defaultReviewDigestLimit)
	}
	if got := normalizeReviewDigestLimit(42); got != 42 {
		t.Fatalf("normalizeReviewDigestLimit(42) = %d, want 42", got)
	}
	if got := normalizeReviewDigestLimit(maxReviewDigestLimit + 10); got != maxReviewDigestLimit {
		t.Fatalf("normalizeReviewDigestLimit(>max) = %d, want %d", got, maxReviewDigestLimit)
	}

	if empty := groupReviewCommentDigests(nil); empty == nil || len(empty) != 0 {
		t.Fatalf("expected non-nil empty batch slice, got %#v", empty)
	}

	batches := groupReviewCommentDigests([]pendingReviewCommentRow{
		{snapshot: ReviewSnapshot{ID: "s1", Title: "First"}, comment: ReviewComment{ID: "c1", SnapshotID: "s1"}},
		{snapshot: ReviewSnapshot{ID: "s2", Title: "Second"}, comment: ReviewComment{ID: "c2", SnapshotID: "s2"}},
		{snapshot: ReviewSnapshot{ID: "s1", Title: "First"}, comment: ReviewComment{ID: "c3", SnapshotID: "s1"}},
	})
	if len(batches) != 2 {
		t.Fatalf("batches len = %d, want 2", len(batches))
	}
	if batches[0].Snapshot.ID != "s1" || len(batches[0].Comments) != 2 || batches[0].Comments[0].ID != "c1" || batches[0].Comments[1].ID != "c3" {
		t.Fatalf("unexpected first batch: %+v", batches[0])
	}
	if batches[1].Snapshot.ID != "s2" || len(batches[1].Comments) != 1 || batches[1].Comments[0].ID != "c2" {
		t.Fatalf("unexpected second batch: %+v", batches[1])
	}

	if err := (&DB{}).MarkReviewCommentsDigested(t.Context(), nil, time.Now()); err != nil {
		t.Fatalf("MarkReviewCommentsDigested(nil) error = %v, want nil", err)
	}
}

func TestReviewSnapshotsRoundTripWithLiveDB(t *testing.T) {
	rawURL := freshDatabase(t)
	d, err := Open(t.Context(), rawURL, HubSet)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	snap := ReviewSnapshot{
		ID:           "snap-1",
		TokenHash:    strings.Repeat("a", 64),
		TokenPreview: "tok1…tok2",
		Title:        "Review Doc",
		Markdown:     "# Title\n\n![img](./pic.png)",
	}
	asset := ReviewSnapshotAsset{
		ID:          "asset-1",
		OriginalRef: "./pic.png",
		Filename:    "pic.png",
		MimeType:    "image/png",
		SizeBytes:   4,
		SHA256:      strings.Repeat("c", 64),
		Data:        []byte{0x89, 'P', 'N', 'G'},
	}
	created, err := d.CreateReviewSnapshot(t.Context(), snap, []ReviewSnapshotAsset{asset})
	if err != nil {
		t.Fatal(err)
	}
	if created.ID != "snap-1" || created.AssetCount != 1 {
		t.Fatalf("unexpected created snapshot: %+v", created)
	}

	if _, err := d.CreateReviewInvite(t.Context(), ReviewSnapshotInvite{
		ID:             "inv-missing",
		SnapshotID:     "no-such-snap",
		ReviewerLabel:  "Ghost",
		BypassPasscode: true,
	}); !errors.Is(err, ErrReviewNotFound) {
		t.Fatalf("CreateReviewInvite missing snapshot err = %v, want ErrReviewNotFound", err)
	}

	exp := time.Now().UTC().Add(24 * time.Hour)
	inv1, err := d.CreateReviewInvite(t.Context(), ReviewSnapshotInvite{
		ID:             "inv-1",
		SnapshotID:     created.ID,
		ReviewerLabel:  "Alice",
		BypassPasscode: true,
		ExpiresAt:      &exp,
	})
	if err != nil {
		t.Fatal(err)
	}
	if inv1.ReviewerLabel != "Alice" || !inv1.BypassPasscode || inv1.ExpiresAt == nil {
		t.Fatalf("unexpected created invite: %+v", inv1)
	}
	if err := d.MarkReviewInviteUsed(t.Context(), inv1.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	gotInv, err := d.ReviewInviteByID(t.Context(), created.ID, inv1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotInv.LastUsedAt == nil {
		t.Fatalf("expected LastUsedAt to be recorded")
	}
	if _, err := d.ReviewInviteByID(t.Context(), created.ID, "missing-inv"); !errors.Is(err, ErrReviewNotFound) {
		t.Fatalf("ReviewInviteByID missing err = %v, want ErrReviewNotFound", err)
	}
	invites, err := d.ListReviewInvites(t.Context(), created.ID)
	if err != nil || len(invites) != 1 {
		t.Fatalf("ListReviewInvites = %+v, %v", invites, err)
	}
	revokedInv1, err := d.RevokeReviewInvite(t.Context(), created.ID, inv1.ID)
	if err != nil || revokedInv1.RevokedAt == nil {
		t.Fatalf("RevokeReviewInvite = %+v, %v", revokedInv1, err)
	}
	revokedInv2, err := d.RevokeReviewInvite(t.Context(), created.ID, inv1.ID)
	if err != nil || !revokedInv2.RevokedAt.Equal(*revokedInv1.RevokedAt) {
		t.Fatalf("RevokeReviewInvite not idempotent: first=%v second=%v err=%v", revokedInv1.RevokedAt, revokedInv2, err)
	}
	if _, err := d.RevokeReviewInvite(t.Context(), created.ID, "missing-inv"); !errors.Is(err, ErrReviewNotFound) {
		t.Fatalf("RevokeReviewInvite missing err = %v, want ErrReviewNotFound", err)
	}

	reviewer, err := d.CreateReviewReviewer(t.Context(), "revr-1", strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateReviewReviewerName(t.Context(), created.ID, reviewer.ID, "Bob"); err != nil {
		t.Fatal(err)
	}
	qStart, qEnd := 2, 7
	c1, err := d.CreateReviewComment(t.Context(), ReviewComment{
		ID:          "c1",
		SnapshotID:  created.ID,
		ReviewerID:  reviewer.ID,
		SectionKey:  "sec-1",
		AuthorName:  "Bob",
		QuoteText:   "Title",
		QuotePrefix: "# ",
		QuoteSuffix: "\n",
		QuoteStart:  &qStart,
		QuoteEnd:    &qEnd,
		InviteID:    inv1.ID,
		InviteLabel: "Alice",
		Body:        "First comment",
		IPHash:      strings.Repeat("e", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c1.QuoteText != "Title" || c1.QuoteStart == nil || *c1.QuoteStart != 2 || c1.InviteLabel != "Alice" {
		t.Fatalf("unexpected persisted quote/invite fields: %+v", c1)
	}
	c2, err := d.CreateReviewComment(t.Context(), ReviewComment{
		ID:         "c2",
		SnapshotID: created.ID,
		ReviewerID: reviewer.ID,
		ParentID:   &c1.ID,
		SectionKey: "sec-1",
		AuthorName: "Bob",
		Body:       "Reply",
		IPHash:     strings.Repeat("e", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c2.ParentID == nil || *c2.ParentID != c1.ID {
		t.Fatalf("unexpected reply parent: %+v", c2)
	}

	_, _, loadedComments, err := d.ReviewSnapshotByID(t.Context(), created.ID)
	if err != nil || len(loadedComments) != 2 || loadedComments[0].QuoteText != "Title" {
		t.Fatalf("ReviewSnapshotByID comments = %+v, %v", loadedComments, err)
	}

	batches, err := d.PendingReviewCommentDigests(t.Context(), time.Now().UTC().Add(time.Minute), 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 || batches[0].Snapshot.ID != created.ID || len(batches[0].Comments) != 2 {
		t.Fatalf("unexpected pending digest batches: %+v", batches)
	}
	if err := d.MarkReviewCommentsDigested(t.Context(), []string{c1.ID, c2.ID}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	batchesAfter, err := d.PendingReviewCommentDigests(t.Context(), time.Now().UTC().Add(time.Minute), 10)
	if err != nil || len(batchesAfter) != 0 {
		t.Fatalf("expected no pending digests after mark, got %+v, %v", batchesAfter, err)
	}

	// Bypass-passcode invite unlocks must stop working when the invite is revoked, while passcode unlocks stay valid.
	invPass, err := d.CreateReviewInvite(t.Context(), ReviewSnapshotInvite{
		ID:             "inv-pass",
		SnapshotID:     created.ID,
		ReviewerLabel:  "Carol",
		BypassPasscode: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	reviewerBypass, err := d.CreateReviewReviewer(t.Context(), "revr-bypass", strings.Repeat("f", 64))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.RecordReviewUnlock(t.Context(), created.ID, reviewerBypass.ID, created.PasscodeVersion, invPass.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordReviewUnlock(t.Context(), created.ID, reviewer.ID, created.PasscodeVersion, ""); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.IsReviewUnlocked(t.Context(), created.ID, reviewerBypass.ID, created.PasscodeVersion); err != nil || !ok {
		t.Fatalf("expected bypass invite unlock before revoke, ok=%v err=%v", ok, err)
	}
	if _, err := d.RevokeReviewInvite(t.Context(), created.ID, invPass.ID); err != nil {
		t.Fatal(err)
	}
	if ok, err := d.IsReviewUnlocked(t.Context(), created.ID, reviewerBypass.ID, created.PasscodeVersion); err != nil || ok {
		t.Fatalf("expected bypass invite unlock cleared after revoke, ok=%v err=%v", ok, err)
	}
	if ok, err := d.IsReviewUnlocked(t.Context(), created.ID, reviewer.ID, created.PasscodeVersion); err != nil || !ok {
		t.Fatalf("expected passcode unlock to remain valid after invite revoke, ok=%v err=%v", ok, err)
	}

	if _, err := d.RevokeReviewSnapshot(t.Context(), created.ID); err != nil {
		t.Fatal(err)
	}
}
