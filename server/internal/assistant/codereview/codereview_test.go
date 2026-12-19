package codereview_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/codereview"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestDecodeRequest(t *testing.T) {
	t.Run("empty body", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/review", nil)
		got, err := codereview.DecodeRequest(r)
		if err != nil || got != (assistantwire.SessionReviewRequest{}) {
			t.Fatalf("empty body = %+v, %v", got, err)
		}
	})
	t.Run("provider launcher prefix", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/review", strings.NewReader(`{"provider":"launcher.codex","model":"gpt-5","effort":"high"}`))
		got, err := codereview.DecodeRequest(r)
		if err != nil || got.Launcher != "codex" || got.Model != "gpt-5" || got.Effort != "high" {
			t.Fatalf("provider body = %+v, %v", got, err)
		}
	})
	t.Run("matching provider and launcher", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodPost, "/review", strings.NewReader(`{"provider":"launcher.codex","launcher":"codex"}`))
		got, err := codereview.DecodeRequest(r)
		if err != nil || got.Launcher != "codex" {
			t.Fatalf("matching provider+launcher = %+v, %v", got, err)
		}
	})
	for _, eff := range []string{"auto", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"} {
		t.Run("valid_effort_"+eff, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/review", strings.NewReader(`{"launcher":"codex","effort":"`+eff+`"}`))
			got, err := codereview.DecodeRequest(r)
			if err != nil || got.Effort != eff {
				t.Fatalf("valid effort %q = %+v, %v", eff, got, err)
			}
		})
	}
	t.Run("oversized body rejected by MaxBytesReader", func(t *testing.T) {
		huge := `{"launcher":"codex","model":"` + strings.Repeat("a", 5000) + `"}`
		r := httptest.NewRequest(http.MethodPost, "/review", strings.NewReader(huge))
		if got, err := codereview.DecodeRequest(r); err == nil {
			t.Fatalf("expected error for oversized body, got %+v", got)
		}
	})
	for _, tc := range []struct {
		name string
		body string
	}{
		{"conflicting provider and launcher", `{"provider":"launcher.codex","launcher":"claude"}`},
		{"non-launcher provider", `{"provider":"legacy.ai"}`},
		{"empty launcher suffix", `{"provider":"launcher."}`},
		{"unknown field", `{"launcher":"codex","extra":true}`},
		{"trailing token", `{"launcher":"codex"}{}`},
		{"control character", `{"launcher":"codex\nclaude"}`},
		{"invalid model id", `{"launcher":"codex","model":"--bad-flag"}`},
		{"invalid effort turbo", `{"launcher":"codex","effort":"turbo"}`},
		{"invalid effort none", `{"launcher":"codex","effort":"none"}`},
		{"invalid effort off", `{"launcher":"codex","effort":"off"}`},
		{"invalid effort uppercase", `{"launcher":"codex","effort":"HIGH"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/review", strings.NewReader(tc.body))
			if got, err := codereview.DecodeRequest(r); err == nil {
				t.Fatalf("expected error for %s, got %+v", tc.name, got)
			}
		})
	}
}

func TestResolveTargetPrecedence(t *testing.T) {
	cfg := assistantwire.ModelBinding{Provider: "launcher.codex", Model: "gpt-5", Effort: "high"}
	cases := []struct {
		name   string
		req    assistantwire.SessionReviewRequest
		cfg    assistantwire.ModelBinding
		source string
		want   assistantwire.SessionReviewTarget
	}{
		{
			name:   "source fallback when neither req nor review.code is set",
			source: "codex",
			want:   assistantwire.SessionReviewTarget{Launcher: "codex"},
		},
		{
			name: "claude fallback when source launcher is empty",
			want: assistantwire.SessionReviewTarget{Launcher: "claude"},
		},
		{
			name:   "review.code beats source launcher",
			cfg:    cfg,
			source: "claude",
			want:   assistantwire.SessionReviewTarget{Launcher: "codex", Model: "gpt-5", Effort: "high"},
		},
		{
			name:   "one-shot launcher override does not inherit review.code model or effort from another provider",
			req:    assistantwire.SessionReviewRequest{Launcher: "claude"},
			cfg:    cfg,
			source: "codex",
			want:   assistantwire.SessionReviewTarget{Launcher: "claude"},
		},
		{
			name:   "one-shot same launcher inherits review.code defaults for omitted fields",
			req:    assistantwire.SessionReviewRequest{Launcher: "codex", Model: "o3"},
			cfg:    cfg,
			source: "claude",
			want:   assistantwire.SessionReviewTarget{Launcher: "codex", Model: "o3", Effort: "high"},
		},
		{
			name:   "one-shot model only overrides review.code model",
			req:    assistantwire.SessionReviewRequest{Model: "o3"},
			cfg:    cfg,
			source: "claude",
			want:   assistantwire.SessionReviewTarget{Launcher: "codex", Model: "o3", Effort: "high"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := codereview.ResolveTarget(tc.req, tc.cfg, tc.source); got != tc.want {
				t.Fatalf("ResolveTarget = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestValidateReadonlyReviewer(t *testing.T) {
	allowed := []struct {
		name     string
		resolved assistantwire.ResolvedLaunchWire
		agent    models.StartAgent
	}{
		{"claude cli", assistantwire.ResolvedLaunchWire{Runtime: "claude", LegacyLauncher: "claude"}, models.StartAgent{Agent: "claude", Source: "builtin"}},
		{"codex cli", assistantwire.ResolvedLaunchWire{Runtime: "codex", LegacyLauncher: "codex"}, models.StartAgent{Agent: "codex", Source: "zshrc"}},
		{"managed claude", assistantwire.ResolvedLaunchWire{Runtime: "claude", LegacyLauncher: "cc-gw"}, models.StartAgent{Agent: "claude", Source: "persona"}},
		{"agy via companion host", assistantwire.ResolvedLaunchWire{Runtime: "agy", LegacyLauncher: "agy", Host: "companion"}, models.StartAgent{Agent: "agy", Source: "persona"}},
	}
	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			if err := codereview.ValidateReadonlyReviewer(tc.resolved, tc.agent); err != nil {
				t.Fatalf("expected allowed, got %v", err)
			}
		})
	}

	refused := []struct {
		name     string
		resolved assistantwire.ResolvedLaunchWire
		agent    models.StartAgent
	}{
		{"omp no-mode", assistantwire.ResolvedLaunchWire{Runtime: "omp", LegacyLauncher: "omp"}, models.StartAgent{Agent: "omp", Source: "zshrc"}},
		{"traex no-mode", assistantwire.ResolvedLaunchWire{Runtime: "traex", LegacyLauncher: "traex"}, models.StartAgent{Agent: "traex", Source: "zshrc"}},
		{"pi work agent", assistantwire.ResolvedLaunchWire{Runtime: "pi", LegacyLauncher: "pi"}, models.StartAgent{Agent: "pi", Source: "zshrc"}},
		{"cursor work agent", assistantwire.ResolvedLaunchWire{Runtime: "cursor", LegacyLauncher: "cursor"}, models.StartAgent{Agent: "cursor", Source: "zshrc"}},
		{"terminal agy without companion", assistantwire.ResolvedLaunchWire{Runtime: "agy", LegacyLauncher: "agy"}, models.StartAgent{Agent: "agy", Source: "path"}},
		{"agy host not companion despite agy source", assistantwire.ResolvedLaunchWire{Runtime: "agy", LegacyLauncher: "agy", Host: ""}, models.StartAgent{Agent: "agy", Source: proto.HostAgy}},
		{"agy engine host rejected", assistantwire.ResolvedLaunchWire{Runtime: "agy", LegacyLauncher: "agy", Host: "terminal"}, models.StartAgent{Agent: "agy", Source: proto.HostAgy}},
		{"unknown other", assistantwire.ResolvedLaunchWire{Runtime: "unknown", LegacyLauncher: "other"}, models.StartAgent{}},
		{"claude desktop", assistantwire.ResolvedLaunchWire{Runtime: "claude", LegacyLauncher: models.ClaudeDesktopLauncher}, models.StartAgent{Agent: "claude", Source: proto.SourceClaudeDesktop}},
		{"codex app", assistantwire.ResolvedLaunchWire{Runtime: "codex", LegacyLauncher: "codex-app"}, models.StartAgent{Agent: "codex", Source: proto.SourceCodexApp}},
		{"runtime source claude", assistantwire.ResolvedLaunchWire{Runtime: "claude", LegacyLauncher: "paseo-cc"}, models.StartAgent{Agent: "claude", Source: "paseo"}},
		{"plan mode excluded", assistantwire.ResolvedLaunchWire{Runtime: "codex", LegacyLauncher: "codex-limited"}, models.StartAgent{Agent: "codex", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf("default", "bypassPermissions")}},
	}
	for _, tc := range refused {
		t.Run("refuse_"+tc.name, func(t *testing.T) {
			err := codereview.ValidateReadonlyReviewer(tc.resolved, tc.agent)
			var re *rpc.Error
			if !errors.As(err, &re) || re.Code != "readonly_unsupported" {
				t.Fatalf("expected readonly_unsupported rpc.Error, got %v", err)
			}
		})
	}
}

func TestListReadonlyReviewers(t *testing.T) {
	launchers := []assistantwire.ConfiguredLauncher{
		{Launcher: proto.Launcher{Name: "claude", DisplayName: "Claude Code", Source: "builtin"}},
		{Launcher: proto.Launcher{Name: "codex", Agent: "codex", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "agy", Agent: "agy", Source: proto.HostAgy, BuiltinCompanion: true}},
		{Launcher: proto.Launcher{Name: "managed-agy", Agent: "agy", Source: "persona"}},
		{Launcher: proto.Launcher{Name: "paseo-agy", Agent: "agy", Source: "paseo", Assistant: true}},
		{Launcher: proto.Launcher{Name: "agy-shell", Agent: "agy", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "omp", Agent: "omp", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "traex", Agent: "traex", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "pi", Agent: "pi", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "cursor", Agent: "cursor", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "claude-desktop", Agent: "claude", Source: proto.SourceClaudeDesktop}},
		{Launcher: proto.Launcher{Name: "codex-limited", Agent: "codex", Source: "zshrc", PermissionModes: proto.PermissionModeSetOf("default")}},
	}
	stored := []models.StoredLauncher{
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "messages", Name: "msg-gw"}, DisplayName: "Messages GW"},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "messages", Name: "own-skipped"}},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "responses", Name: "resp-gw"}},
		{ManagedLauncher: proto.ManagedLauncher{Kind: "api", API: "messages", Name: "hidden-msg"}},
	}
	got := codereview.ListReadonlyReviewers(launchers, stored, []string{"hidden-msg"}, func(l models.StoredLauncher) bool {
		return l.Name != "own-skipped"
	})
	var names []string
	for _, opt := range got {
		names = append(names, opt.Launcher)
	}
	want := []string{"claude", "codex", "agy", "managed-agy", "msg-gw"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("ListReadonlyReviewers = %v, want %v (%+v)", names, want, got)
	}

	// Machine without a non-runtime Claude installation must not list managed Messages API providers.
	codexOnly := []assistantwire.ConfiguredLauncher{
		{Launcher: proto.Launcher{Name: "codex", Agent: "codex", Source: "zshrc"}},
		{Launcher: proto.Launcher{Name: "paseo-claude", Agent: "claude", Source: "paseo"}},
	}
	gotCodexOnly := codereview.ListReadonlyReviewers(codexOnly, stored, nil, func(models.StoredLauncher) bool { return true })
	if len(gotCodexOnly) != 1 || gotCodexOnly[0].Launcher != "codex" {
		t.Fatalf("codex-only machine listed unexpected reviewers: %+v", gotCodexOnly)
	}
}

func TestBuildInteractionFallbackMarkdownAndClassifyAnswer(t *testing.T) {
	count, blocking := 2, 1
	longLine := strings.Repeat("finding detail ", 200)
	in := assistantwire.SessionReviewCardInput{
		ID:                wireids.InteractionID("review_1"),
		MachineID:         wireids.MachineID("mac"),
		SessionID:         wireids.SessionID("src-1"),
		ReviewerSessionID: wireids.SessionID("rev-1"),
		SessionTitle:      "Fix login",
		Cwd:               "/repo",
		Launcher:          "codex",
		Model:             "gpt-5",
		Language:          string(i18n.En),
		Findings:          "1. P0 `login.go:11` " + longLine + "\n<review-findings count=\"2\" blocking=\"1\"/>",
		FindingsCount:     &count,
		BlockingCount:     &blocking,
		CreatedAt:         time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC),
	}
	ix := codereview.BuildInteraction(in)
	if ix.Format != "markdown" {
		t.Fatalf("Format = %q, want markdown", ix.Format)
	}
	if ix.ReviewerLauncher != "codex" || ix.ReviewerModel != "gpt-5" || ix.ReviewBlockingCount == nil || *ix.ReviewBlockingCount != 1 {
		t.Fatalf("structured review metadata missing: %+v", ix)
	}
	if !strings.Contains(ix.Summary, "2 findings") || !strings.Contains(ix.Summary, "1 blocking") || !strings.Contains(ix.Summary, "codex (gpt-5)") {
		t.Fatalf("unexpected Summary = %q", ix.Summary)
	}
	q := ix.Questions[0]
	if strings.Contains(q.Question, "review-findings") {
		t.Fatalf("marker leaked into fallback question: %q", q.Question)
	}
	lines := strings.Split(q.Question, "\n")
	if len(lines) < 4 || lines[0] != "Independent review" || lines[1] != ix.Summary || lines[2] != "" {
		t.Fatalf("fallback layout wrong:\n%s", q.Question)
	}
	bodyRunes := utf8.RuneCountInString(strings.Join(lines[3:], "\n"))
	if bodyRunes < 1500 || bodyRunes > 1800 {
		t.Fatalf("clipped body runes = %d, want deterministic ~1600-1800 range", bodyRunes)
	}
	if got := codereview.ClassifyAnswer(ix, proto.Resolution{Answers: map[string]string{q.Question: q.Options[0].Label}}); got != codereview.AnswerSend {
		t.Fatalf("Send classification = %q", got)
	}
	if got := codereview.ClassifyAnswer(ix, proto.Resolution{Answers: map[string]string{q.Question: q.Options[1].Label}}); got != codereview.AnswerDismiss {
		t.Fatalf("Dismiss option classification = %q", got)
	}
	if got := codereview.ClassifyAnswer(ix, proto.Resolution{Dismiss: true}); got != codereview.AnswerDismiss {
		t.Fatalf("Dismiss flag classification = %q", got)
	}
	if got := codereview.ClassifyAnswer(ix, proto.Resolution{Answers: map[string]string{q.Question: "other"}}); got != "" {
		t.Fatalf("unexpected classification for unknown answer: %q", got)
	}
}

func TestExtractUserAsksAndNewUUID(t *testing.T) {
	items := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, ClientMsgID: "u1", Text: "Fix login"},
		{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "reasoning"},
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "injected", Injected: &proto.Injected{Kind: proto.InjectedFollowup}},
		{Seq: 4, Role: "user", Kind: proto.KindText, From: "peer", Text: "peer msg"},
		{Seq: 5, Role: "user", Kind: proto.KindText, ClientMsgID: "u2", Text: "Add regression test"},
	}
	got := codereview.ExtractUserAsks(items)
	if got != "Fix login\n\nAdd regression test" {
		t.Fatalf("ExtractUserAsks = %q", got)
	}
	u1, u2 := codereview.NewUUID(), codereview.NewUUID()
	if len(u1) != 36 || u1 == u2 {
		t.Fatalf("NewUUID = %q, %q", u1, u2)
	}
}

func TestFormatFallbackMarkdownUnicodeAndMarkerSanitization(t *testing.T) {
	count, blocking := 3, 1
	markers := strings.Join([]string{
		`<REVIEW-FINDINGS blocking='1' count='3' extra="note" />`,
		`<Review-Findings count=3 blocking=1/>`,
		`<review-findings <review-findings count="1" blocking="0"/> count="3" blocking="1"/>`,
	}, "\n")
	// Include multi-byte UTF-8: Chinese, emoji, and Turkish dotted capital İ (whose ToLower changes byte length).
	body := "İ问题审查 🔍：" + strings.Repeat("中文评审细节🚀İ ", 300) + "\n" + markers
	out := codereview.FormatFallbackMarkdown(assistantwire.SessionReviewCardInput{
		Language:      string(i18n.ZhHans),
		Launcher:      "codex",
		Model:         "gpt-5",
		Findings:      body,
		FindingsCount: &count,
		BlockingCount: &blocking,
	})
	if !utf8.ValidString(out) {
		t.Fatalf("output is not valid UTF-8")
	}
	if strings.Contains(strings.ToLower(out), "review-findings") {
		t.Fatalf("marker leaked into fallback markdown:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 4 || lines[2] != "" {
		t.Fatalf("unexpected fallback layout:\n%s", out)
	}
	bodyRunes := utf8.RuneCountInString(strings.Join(lines[3:], "\n"))
	if bodyRunes < 1500 || bodyRunes > 1800 {
		t.Fatalf("unicode clipped body runes = %d, want ~1600-1800", bodyRunes)
	}
}
