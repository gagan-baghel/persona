package selfcheck

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestMeasureTextUTF8BytesAndLines(t *testing.T) {
	cases := []struct {
		name      string
		text      string
		wantBytes int64
		wantLines int
	}{
		{"empty", "", 0, 0},
		{"single_no_nl", "hello", 5, 1},
		{"single_with_nl", "hello\n", 6, 1},
		{"multi_no_trailing_nl", "a\nb\nc", 5, 3},
		{"multi_with_trailing_nl", "a\nb\nc\n", 6, 3},
		{"crlf", "a\r\nb\r\n", 6, 2},
		{"only_newline", "\n", 1, 1},
		// Multi-byte UTF-8: 2 Chinese chars (6 bytes) + '\n' (1 byte) + 3 Japanese chars (9 bytes) = 16 bytes, 2 lines.
		{"utf8_multibyte", "\u4e2d\u6587\n\u65e5\u672c\u8a9e", 16, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, l := MeasureText(tc.text)
			if b != tc.wantBytes || l != tc.wantLines {
				t.Fatalf("MeasureText = (%d, %d), want (%d, %d)", b, l, tc.wantBytes, tc.wantLines)
			}
			bb, bl := MeasureBytes([]byte(tc.text))
			if bb != tc.wantBytes || bl != tc.wantLines {
				t.Fatalf("MeasureBytes = (%d, %d), want (%d, %d)", bb, bl, tc.wantBytes, tc.wantLines)
			}
		})
	}
}

func TestBloatThresholdBoundariesAndEnumValidity(t *testing.T) {
	for _, sev := range []assistantwire.SelfCheckBloatSeverity{
		assistantwire.SelfCheckBloatOK,
		assistantwire.SelfCheckBloatWarn,
		assistantwire.SelfCheckBloatCritical,
	} {
		if !sev.Valid() {
			t.Fatalf("expected severity %q valid", sev)
		}
	}
	if assistantwire.SelfCheckBloatSeverity("invalid").Valid() {
		t.Fatal("invalid severity unexpectedly valid")
	}
	for _, kind := range []assistantwire.SelfCheckBloatKind{
		assistantwire.SelfCheckBloatAssistantNotes,
		assistantwire.SelfCheckBloatDirectionNotes,
		assistantwire.SelfCheckBloatRepoInstruction,
	} {
		if !kind.Valid() {
			t.Fatalf("expected kind %q valid", kind)
		}
	}
	if assistantwire.SelfCheckBloatKind("other").Valid() {
		t.Fatal("invalid kind unexpectedly valid")
	}
	if !assistantwire.SelfCheckRecInstructionBloat.Valid() {
		t.Fatal("SelfCheckRecInstructionBloat must be valid")
	}

	surfaces := []struct {
		name string
		warn int64
		crit int64
	}{
		{"assistant.notes", AssistantNotesWarnBytes, AssistantNotesCriticalBytes},
		{"direction.notes", DirectionNotesWarnBytes, DirectionNotesCriticalBytes},
		{"repo_instruction", RepoInstructionWarnBytes, RepoInstructionCriticalBytes},
	}
	for _, s := range surfaces {
		t.Run(s.name, func(t *testing.T) {
			if got := ClassifyBloatSeverity(s.warn-1, s.warn, s.crit); got != assistantwire.SelfCheckBloatOK {
				t.Fatalf("warn-1 (%d) = %q, want ok", s.warn-1, got)
			}
			if got := ClassifyBloatSeverity(s.warn, s.warn, s.crit); got != assistantwire.SelfCheckBloatWarn {
				t.Fatalf("warn (%d) = %q, want warn", s.warn, got)
			}
			if got := ClassifyBloatSeverity(s.crit-1, s.warn, s.crit); got != assistantwire.SelfCheckBloatWarn {
				t.Fatalf("crit-1 (%d) = %q, want warn", s.crit-1, got)
			}
			if got := ClassifyBloatSeverity(s.crit, s.warn, s.crit); got != assistantwire.SelfCheckBloatCritical {
				t.Fatalf("crit (%d) = %q, want critical", s.crit, got)
			}
		})
	}
}

func TestAuditInstructionBloatSortingPrivacyTop3AndQuietActionable(t *testing.T) {
	ctx := context.Background()
	secretA := "SECRET_OWNER_NOTE_TOKEN_918273"
	secretD := "SECRET_DIRECTION_NOTE_TOKEN_445566"
	secretR := "SECRET_REPO_INSTRUCTION_TOKEN_778899"

	assistantNotes := secretA + strings.Repeat("a", int(AssistantNotesWarnBytes)-len(secretA)) // exact 12 KiB -> warn
	dirCritNotes := secretD + strings.Repeat("b", int(DirectionNotesCriticalBytes)-len(secretD)+100)
	dirOKNotes := "small direction note\nline 2"
	repoCritBytes := RepoInstructionCriticalBytes + 2048 // 34 KiB -> critical
	repoWarnBytes := RepoInstructionWarnBytes + 512      // 24.5 KiB -> warn

	repos := DedupeRepoTargets([]RepoTarget{
		NewRepoTarget("m1", "/Users/private-owner/secret-parent/alpha"),
		NewRepoTarget("m1", "/Users/private-owner/secret-parent/alpha/"), // duplicate normalized
		NewRepoTarget("m2", "/Users/private-owner/other-parent/beta"),
		NewRepoTarget("m3", "/Users/private-owner/offline-parent/gamma"),
	}, nil, BloatMaxRepos)
	if len(repos) != 3 {
		t.Fatalf("deduped repos len = %d, want 3", len(repos))
	}

	probe := func(_ context.Context, machine, repoRoot string) ([]RepoFileMeasure, int) {
		switch machine {
		case "m1":
			// Only AGENTS.md exists; CLAUDE.md missing (not skipped).
			_ = secretR // verify content is never passed into RepoFileMeasure
			return []RepoFileMeasure{NewRepoFileMeasure("AGENTS.md", repoCritBytes, 510)}, 0
		case "m2":
			return []RepoFileMeasure{
				NewRepoFileMeasure("CLAUDE.md", repoWarnBytes, 320),
				NewRepoFileMeasure("AGENTS.md", 1024, 25),
			}, 0
		case "m3":
			// Offline node -> fail-open skip.
			return nil, 1
		default:
			return nil, 0
		}
	}

	bloat := AuditInstructionBloat(
		ctx,
		assistantNotes,
		[]DirectionNoteInput{
			NewDirectionNoteInput("dir_crit", "Core API", dirCritNotes),
			NewDirectionNoteInput("dir_ok", "Docs", dirOKNotes),
			NewDirectionNoteInput("dir_empty", "Empty", ""),
		},
		repos,
		false,
		probe,
	)

	if bloat.Unknown {
		t.Fatal("expected Unknown=false")
	}
	if bloat.CriticalCount != 2 || bloat.WarnCount != 2 {
		t.Fatalf("counts = crit:%d warn:%d, want 2/2 (items=%+v)", bloat.CriticalCount, bloat.WarnCount, bloat.Items)
	}
	if bloat.RepoFilesChecked != 3 || bloat.RepoFilesSkipped != 1 {
		t.Fatalf("repo files checked=%d skipped=%d, want 3/1", bloat.RepoFilesChecked, bloat.RepoFilesSkipped)
	}
	if len(bloat.Items) != 6 {
		t.Fatalf("items len = %d, want 6", len(bloat.Items))
	}

	// Deterministic order: critical desc by bytes (alpha/AGENTS.md 34KiB, direction:Core API 16KiB+),
	// then warn desc by bytes (beta/CLAUDE.md 24.5KiB, assistant.notes 12KiB), then ok desc by bytes.
	wantOrder := []struct {
		target string
		sev    assistantwire.SelfCheckBloatSeverity
	}{
		{"alpha/AGENTS.md", assistantwire.SelfCheckBloatCritical},
		{"direction:Core API", assistantwire.SelfCheckBloatCritical},
		{"beta/CLAUDE.md", assistantwire.SelfCheckBloatWarn},
		{"assistant.notes", assistantwire.SelfCheckBloatWarn},
		{"beta/AGENTS.md", assistantwire.SelfCheckBloatOK},
		{"direction:Docs", assistantwire.SelfCheckBloatOK},
	}
	for i, w := range wantOrder {
		got := bloat.Items[i]
		if got.Target != w.target || got.Severity != w.sev {
			t.Fatalf("item[%d] = (%q, %q), want (%q, %q)", i, got.Target, got.Severity, w.target, w.sev)
		}
	}

	// Attach to an otherwise healthy SelfCheckReport -> Actionable() MUST stay false, healthy_day preserved,
	// and bloat recommendation lists ONLY Top 3 bloated items (never the 4th item assistant.notes).
	rep := assistantwire.SelfCheckReport{
		WindowHours:      24,
		InstructionBloat: bloat,
	}
	rep.Recommendations = BuildRecommendations(i18n.En, &rep, nil, 0, "", 10, 1, 5)
	rep.Lines = RenderLines(i18n.En, rep, nil)

	if rep.Actionable() {
		t.Fatalf("report with only instruction bloat MUST NOT be Actionable: recs=%+v", rep.Recommendations)
	}
	if len(rep.Recommendations) != 2 ||
		rep.Recommendations[0].Code != assistantwire.SelfCheckRecHealthyDay ||
		rep.Recommendations[1].Code != assistantwire.SelfCheckRecInstructionBloat {
		t.Fatalf("unexpected recommendations = %+v", rep.Recommendations)
	}
	rec := rep.Recommendations[1]
	if rec.Count != 4 || rec.Target != "alpha/AGENTS.md" {
		t.Fatalf("bloat rec count/target = (%d, %q), want (4, alpha/AGENTS.md)", rec.Count, rec.Target)
	}
	for _, mustInclude := range []string{"alpha/AGENTS.md", "direction:Core API", "beta/CLAUDE.md"} {
		if !strings.Contains(rec.Message, mustInclude) {
			t.Fatalf("bloat rec missing top-3 item %q: %s", mustInclude, rec.Message)
		}
	}
	if strings.Contains(rec.Message, "assistant.notes") {
		t.Fatalf("bloat rec should cap at Top 3 items and omit 4th item assistant.notes: %s", rec.Message)
	}

	// Zero content leakage and zero raw full host paths in serialized report or rendered lines.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	allText := string(raw) + "\n" + strings.Join(rep.Lines, "\n")
	for _, forbidden := range []string{secretA, secretD, secretR, "/Users/", "private-owner", "secret-parent", "other-parent"} {
		if strings.Contains(allText, forbidden) {
			t.Fatalf("bloat report leaked forbidden string %q:\n%s", forbidden, allText)
		}
	}
}

func TestAuditInstructionBloatEmptyItemsAndCanceledBudget(t *testing.T) {
	empty := AuditInstructionBloat(context.Background(), "", nil, nil, false, nil)
	if empty.Items == nil || len(empty.Items) != 0 {
		t.Fatalf("expected non-nil empty Items slice, got %#v", empty.Items)
	}
	raw, err := json.Marshal(empty)
	if err != nil {
		t.Fatalf("marshal empty bloat: %v", err)
	}
	if !strings.Contains(string(raw), `"items":[]`) {
		t.Fatalf("expected JSON empty array items:[], got %s", raw)
	}

	// Pre-canceled context skips all repo probes cleanly without invoking probe.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := 0
	repos := []RepoTarget{NewRepoTarget("m1", "/work/r1"), NewRepoTarget("m2", "/work/r2")}
	res := AuditInstructionBloat(cctx, "", nil, repos, false, func(context.Context, string, string) ([]RepoFileMeasure, int) {
		called++
		return nil, 0
	})
	if called != 0 || res.RepoFilesSkipped != 2 {
		t.Fatalf("canceled ctx called=%d skipped=%d, want 0/2", called, res.RepoFilesSkipped)
	}
}

func TestProbeLocalInstructionFiles(t *testing.T) {
	dir := t.TempDir()
	// Empty dir: neither AGENTS.md nor CLAUDE.md exists -> 0 checked, 0 skipped.
	measures, skipped := ProbeLocalInstructionFiles(context.Background(), dir)
	if len(measures) != 0 || skipped != 0 {
		t.Fatalf("empty dir = (%+v, %d), want empty/0", measures, skipped)
	}

	// Add AGENTS.md (normal UTF-8) and CLAUDE.md (> BloatMaxReadBytes to verify bounded read).
	agentsContent := "# Rules\n\u4e2d\u6587\u89c4\u5219\nLine 3"
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(agentsContent), 0o600); err != nil {
		t.Fatal(err)
	}
	hugeSize := BloatMaxReadBytes + 4096
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), make([]byte, hugeSize), 0o600); err != nil {
		t.Fatal(err)
	}

	measures, skipped = ProbeLocalInstructionFiles(context.Background(), dir)
	if skipped != 0 || len(measures) != 2 {
		t.Fatalf("measures=%+v skipped=%d, want 2/0", measures, skipped)
	}
	if measures[0].FileName() != "AGENTS.md" || measures[0].Size() != int64(len(agentsContent)) || measures[0].Lines() != 3 {
		t.Fatalf("AGENTS.md measure = %+v, want size=%d lines=3", measures[0], len(agentsContent))
	}
	if measures[1].FileName() != "CLAUDE.md" || measures[1].Size() != hugeSize || measures[1].Lines() != 0 {
		t.Fatalf("CLAUDE.md huge measure = %+v, want size=%d lines=0", measures[1], hugeSize)
	}

	// Pre-canceled context returns skipped=1 without hanging.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, skipped = ProbeLocalInstructionFiles(cctx, dir)
	if skipped != 1 {
		t.Fatalf("canceled local probe skipped=%d, want 1", skipped)
	}

	// Symlink pointing outside repoRoot MUST be refused (no path escape) and counted as skipped.
	outsideDir := t.TempDir()
	outsideSecret := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("secret-outside-content"), 0o600); err != nil {
		t.Fatal(err)
	}
	escapeRepo := t.TempDir()
	if err := os.Symlink(outsideSecret, filepath.Join(escapeRepo, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	measures, skipped = ProbeLocalInstructionFiles(context.Background(), escapeRepo)
	if len(measures) != 0 || skipped != 1 {
		t.Fatalf("symlink escape probe = (%+v, %d), want empty/1", measures, skipped)
	}

	// Traversal path with ".." MUST be rejected.
	measures, skipped = ProbeLocalInstructionFiles(context.Background(), dir+"/../"+filepath.Base(dir))
	if len(measures) != 0 || skipped != 1 {
		t.Fatalf("traversal probe = (%+v, %d), want empty/1", measures, skipped)
	}
}

func TestSafeRepoLabelsDisambiguationAndCap(t *testing.T) {
	labels := SafeRepoLabels([]RepoTarget{
		NewRepoTarget("box-a", "/Users/alice/team-x/app"),
		NewRepoTarget("box-b", "/Users/alice/team-y/app"),
		NewRepoTarget("box-a", "/Users/alice/solo"),
	})
	if labels[0] != "box-a/app" || labels[1] != "box-b/app" || labels[2] != "solo" {
		t.Fatalf("SafeRepoLabels = %v", labels)
	}
	for _, l := range labels {
		if strings.Contains(l, "Users") || strings.Contains(l, "alice") {
			t.Fatalf("SafeRepoLabels leaked user path segment: %q", l)
		}
	}

	// Same machine: /Users/alice/app + /Users/alice/work/app MUST NOT leak username "alice" and MUST be unique.
	userLabels := SafeRepoLabels([]RepoTarget{
		NewRepoTarget("m1", "/Users/alice/app"),
		NewRepoTarget("m1", "/Users/alice/work/app"),
	})
	if userLabels[0] == userLabels[1] {
		t.Fatalf("expected distinct labels for colliding same-machine repos, got %v", userLabels)
	}
	for _, l := range userLabels {
		if strings.Contains(l, "alice") || strings.Contains(l, "Users") {
			t.Fatalf("SafeRepoLabels leaked username: %v", userLabels)
		}
	}

	// Same machine + different OS usernames under /Users and /home and Windows C:\Users -> no username leak, unique suffixes.
	multiUserLabels := SafeRepoLabels([]RepoTarget{
		NewRepoTarget("m1", "/Users/alice/app"),
		NewRepoTarget("m1", "/home/bob/app"),
		NewRepoTarget("m1", `C:\Users\carol\app`),
	})
	seenMulti := map[string]bool{}
	for _, l := range multiUserLabels {
		for _, secretUser := range []string{"alice", "bob", "carol", "Users", "home"} {
			if strings.Contains(strings.ToLower(l), strings.ToLower(secretUser)) {
				t.Fatalf("SafeRepoLabels leaked %q in %v", secretUser, multiUserLabels)
			}
		}
		if seenMulti[l] {
			t.Fatalf("SafeRepoLabels produced duplicate label %q in %v", l, multiUserLabels)
		}
		seenMulti[l] = true
	}

	// Identical safe parent + basename on different roots MUST still produce distinct labels (#1, #2).
	dupParent := SafeRepoLabels([]RepoTarget{
		NewRepoTarget("", "/work/a/sub/app"),
		NewRepoTarget("", "/work/b/sub/app"),
	})
	if dupParent[0] == dupParent[1] || dupParent[0] != "sub/app#1" || dupParent[1] != "sub/app#2" {
		t.Fatalf("expected distinct suffixed labels [sub/app#1 sub/app#2], got %v", dupParent)
	}

	// Literal "app#1" basenames MUST NOT collide with generated "#1" disambiguation suffixes (with or without machine).
	for _, tc := range []struct {
		name  string
		repos []RepoTarget
	}{
		{
			name: "with_machine",
			repos: []RepoTarget{
				NewRepoTarget("m1", "/Users/alice/app"),
				NewRepoTarget("m1", "/Users/bob/app"),
				NewRepoTarget("m1", "/work/x/app#1"),
				NewRepoTarget("m2", "/work/y/app#1"),
			},
		},
		{
			name: "without_machine",
			repos: []RepoTarget{
				NewRepoTarget("", "/Users/alice/app"),
				NewRepoTarget("", "/Users/bob/app"),
				NewRepoTarget("", "/work/app#1"),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := SafeRepoLabels(tc.repos)
			seen := make(map[string]bool, len(got))
			for _, l := range got {
				if seen[l] {
					t.Fatalf("duplicate label %q in %v", l, got)
				}
				seen[l] = true
				for _, secret := range []string{"alice", "bob", "Users"} {
					if strings.Contains(l, secret) {
						t.Fatalf("SafeRepoLabels leaked %q in %v", secret, got)
					}
				}
			}
		})
	}

	// DedupeRepoTargets caps at BloatMaxRepos.
	many := make([]RepoTarget, 0, BloatMaxRepos+5)
	for i := range BloatMaxRepos + 5 {
		many = append(many, NewRepoTarget("m1", filepath.Join("/work", "repo-"+string(rune('a'+i)))))
	}
	if got := DedupeRepoTargets(many, nil, BloatMaxRepos); len(got) != BloatMaxRepos {
		t.Fatalf("capped len = %d, want %d", len(got), BloatMaxRepos)
	}
}

func TestAppendExtensionInstructionsBloat(t *testing.T) {
	if !assistantwire.SelfCheckBloatExtensionInstructions.Valid() {
		t.Fatal("SelfCheckBloatExtensionInstructions.Valid() = false")
	}
	bloat := AuditInstructionBloat(context.Background(), "", nil, nil, false, nil)
	AppendExtensionInstructionsBloat(bloat, "")
	if len(bloat.Items) != 0 {
		t.Fatalf("empty extension instructions should not append item: %+v", bloat.Items)
	}

	marker := "EXT_GUIDE_CONTENT_MARKER"
	text := marker + "\n" + strings.Repeat("guide line\n", 1800) // > 19 KiB -> critical
	AppendExtensionInstructionsBloat(bloat, text)
	if bloat.CriticalCount != 1 || bloat.WarnCount != 0 || len(bloat.Items) != 1 {
		t.Fatalf("unexpected bloat summary: %+v", bloat)
	}
	it := bloat.Items[0]
	if it.Kind != assistantwire.SelfCheckBloatExtensionInstructions || it.Target != "extension_instructions" {
		t.Fatalf("unexpected item kind/target: %+v", it)
	}
	if it.Bytes != int64(len(text)) || it.Lines <= 0 || it.Severity != assistantwire.SelfCheckBloatCritical {
		t.Fatalf("unexpected item metrics: %+v", it)
	}

	rep := assistantwire.SelfCheckReport{WindowHours: 24, InstructionBloat: bloat}
	rep.Recommendations = BuildRecommendations(i18n.En, &rep, nil, 0, "", 10, 1, 5)
	if rep.Actionable() {
		t.Fatalf("extension_instructions bloat must not flip Actionable(): %+v", rep.Recommendations)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), marker) {
		t.Fatalf("serialized bloat report leaked extension content")
	}
}
