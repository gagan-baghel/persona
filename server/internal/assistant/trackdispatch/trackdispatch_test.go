package trackdispatch

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestEditable(t *testing.T) {
	cases := []struct {
		name     string
		slug     string
		builtin  bool
		archived bool
		want     bool
	}{
		{"builtin health active", identity.SpaceHealth, true, false, true},
		{"builtin health archived", identity.SpaceHealth, true, true, false},
		{"other builtin active", "other", true, false, false},
		{"user track active", "qa-plain", false, false, true},
		{"user track archived", "qa-plain", false, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Editable(tc.slug, tc.builtin, tc.archived); got != tc.want {
				t.Fatalf("Editable(%q, %v, %v) = %v, want %v", tc.slug, tc.builtin, tc.archived, got, tc.want)
			}
		})
	}
}

func TestUpdateBuiltinValidationAndWholeBlockReplace(t *testing.T) {
	ctx := t.Context()
	var st platformtest.MemStore

	if status, err := UpdateBuiltin(ctx, &st, "other-builtin", 1, assistantwire.TrackChange{Revision: 1}); status != http.StatusForbidden || err == nil {
		t.Fatalf("non-health builtin: status=%d err=%v, want 403", status, err)
	}

	strVal := "x"
	cats := []string{"finance"}
	arch := true
	for _, tc := range []struct {
		name string
		in   assistantwire.TrackChange
	}{
		{"title", assistantwire.TrackChange{Revision: 1, Title: &strVal}},
		{"icon", assistantwire.TrackChange{Revision: 1, Icon: &strVal}},
		{"description", assistantwire.TrackChange{Revision: 1, Description: &strVal}},
		{"default_categories", assistantwire.TrackChange{Revision: 1, DefaultCategories: &cats}},
		{"template", assistantwire.TrackChange{Revision: 1, Template: &strVal}},
		{"archived", assistantwire.TrackChange{Revision: 1, Archived: &arch}},
		{"usage key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"usage":[]}`)}},
		{"attention key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"attention":{"push_cap":"P2"}}`)}},
		{"rhythms key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"rhythms":[]}`)}},
		{"capture_target key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"capture_target":true}`)}},
		{"sidebar key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"sidebar":{"icon":"leaf"}}`)}},
		{"workdir_root key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"workdir_root":"work"}`)}},
		{"supervisor key", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"supervisor":{}}`)}},
		{"dispatch plus usage", assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{"dispatch":{"launcher":"codex"},"usage":[]}`)}},
	} {
		t.Run("forbidden/"+tc.name, func(t *testing.T) {
			if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, 1, tc.in); status != http.StatusForbidden || err == nil {
				t.Fatalf("status=%d err=%v, want 403", status, err)
			}
		})
	}

	tooLong := strings.Repeat("a", maxFieldLen+1)
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"array override", `[1,2]`},
		{"string override", `"bad"`},
		{"dispatch non-object", `{"dispatch":"codex"}`},
		{"allow_external_adapters", `{"dispatch":{"allow_external_adapters":true}}`},
		{"machine field", `{"dispatch":{"machine":"m1"}}`},
		{"pool field", `{"dispatch":{"pool":"p1"}}`},
		{"workdir field", `{"dispatch":{"workdir":"/tmp"}}`},
		{"host field", `{"dispatch":{"host":"h1"}}`},
		{"speed field", `{"dispatch":{"speed":"fast"}}`},
		{"capability field", `{"dispatch":{"capability":"c1"}}`},
		{"unknown field", `{"dispatch":{"unknown":1}}`},
		{"external launcher", `{"dispatch":{"launcher":"` + proto.ExternalLauncherPrefix + `0123456789abcdef0123456789abcdef"}}`},
		{"bad model id", `{"dispatch":{"model":"bad model with spaces"}}`},
		{"bad effort", `{"dispatch":{"effort":"turbo"}}`},
		{"control char launcher", `{"dispatch":{"launcher":"bad\nname"}}`},
		{"long launcher", `{"dispatch":{"launcher":"` + tooLong + `"}}`},
		{"oversized override", `{"dispatch":{"launcher":"` + strings.Repeat("x", MaxOverrideBytes) + `"}}`},
	} {
		t.Run("bad_request/"+tc.name, func(t *testing.T) {
			in := assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(tc.raw)}
			if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, 1, in); status != http.StatusBadRequest || err == nil {
				t.Fatalf("status=%d err=%v, want 400", status, err)
			}
		})
	}

	// Save initial dispatch override.
	in := assistantwire.TrackChange{
		Revision:       1,
		ConfigOverride: json.RawMessage(`{"dispatch":{"launcher":"codex","model":"gpt-5","effort":"high"}}`),
	}
	if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, 1, in); status != 0 || err != nil {
		t.Fatalf("save dispatch: status=%d err=%v", status, err)
	}
	dp, rev, err := ReadBuiltin(ctx, &st, identity.SpaceHealth)
	if err != nil || rev != 2 || dp == nil || dp.Launcher != "codex" || dp.Model != "gpt-5" || dp.Effort != "high" {
		t.Fatalf("after save: dp=%+v rev=%d err=%v", dp, rev, err)
	}

	// Empty override object is a no-op (keeps stored dispatch) and checks revision.
	if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, rev, assistantwire.TrackChange{Revision: 1, ConfigOverride: json.RawMessage(`{}`)}); status != http.StatusConflict || !errors.Is(err, db.ErrTrackRevision) {
		t.Fatalf("empty override stale rev: status=%d err=%v, want 409", status, err)
	}
	if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, rev, assistantwire.TrackChange{Revision: rev, ConfigOverride: json.RawMessage(`{}`)}); status != 0 || err != nil {
		t.Fatalf("empty override no-op: status=%d err=%v", status, err)
	}
	dp, rev2, err := ReadBuiltin(ctx, &st, identity.SpaceHealth)
	if err != nil || rev2 != rev || dp == nil || dp.Launcher != "codex" || dp.Model != "gpt-5" {
		t.Fatalf("after no-op: dp=%+v rev=%d err=%v", dp, rev2, err)
	}

	// Whole-block replacement: switching launcher clears previous model and effort.
	replace := assistantwire.TrackChange{
		Revision:       rev,
		ConfigOverride: json.RawMessage(`{"dispatch":{"launcher":"claude"}}`),
	}
	if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, rev, replace); status != 0 || err != nil {
		t.Fatalf("replace dispatch: status=%d err=%v", status, err)
	}
	dp, rev, err = ReadBuiltin(ctx, &st, identity.SpaceHealth)
	if err != nil || rev != 3 || dp == nil || dp.Launcher != "claude" || dp.Model != "" || dp.Effort != "" {
		t.Fatalf("after whole-block replace: dp=%+v rev=%d err=%v", dp, rev, err)
	}

	// Clearing via {"dispatch": null} sets dispatch to nil and bumps revision.
	clearIn := assistantwire.TrackChange{
		Revision:       rev,
		ConfigOverride: json.RawMessage(`{"dispatch":null}`),
	}
	if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, rev, clearIn); status != 0 || err != nil {
		t.Fatalf("clear dispatch: status=%d err=%v", status, err)
	}
	dp, rev, err = ReadBuiltin(ctx, &st, identity.SpaceHealth)
	if err != nil || rev != 4 || dp != nil {
		t.Fatalf("after clear: dp=%+v rev=%d err=%v", dp, rev, err)
	}

	// Empty dispatch object {"dispatch": {}} normalizes to nil and bumps revision.
	emptyObj := assistantwire.TrackChange{
		Revision:       rev,
		ConfigOverride: json.RawMessage(`{"dispatch":{}}`),
	}
	if status, err := UpdateBuiltin(ctx, &st, identity.SpaceHealth, rev, emptyObj); status != 0 || err != nil {
		t.Fatalf("empty dispatch obj: status=%d err=%v", status, err)
	}
	dp, rev, err = ReadBuiltin(ctx, &st, identity.SpaceHealth)
	if err != nil || rev != 5 || dp != nil {
		t.Fatalf("after empty dispatch obj: dp=%+v rev=%d err=%v", dp, rev, err)
	}
}

func TestUpdateBuiltinConcurrentConflict(t *testing.T) {
	ctx := t.Context()
	var st platformtest.MemStore
	var wg sync.WaitGroup
	results := make(chan int, 2)
	for _, launcher := range []string{"codex", "claude"} {
		wg.Add(1)
		go func(l string) {
			defer wg.Done()
			status, _ := UpdateBuiltin(ctx, &st, identity.SpaceHealth, 1, assistantwire.TrackChange{
				Revision:       1,
				ConfigOverride: json.RawMessage(`{"dispatch":{"launcher":"` + l + `"}}`),
			})
			results <- status
		}(launcher)
	}
	wg.Wait()
	close(results)
	okCount, conflictCount := 0, 0
	for code := range results {
		switch code {
		case 0:
			okCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected status %d", code)
		}
	}
	if okCount != 1 || conflictCount != 1 {
		t.Fatalf("concurrent update: ok=%d conflict=%d, want 1 and 1", okCount, conflictCount)
	}
}

func TestReadBuiltinSanitizesStoredFields(t *testing.T) {
	ctx := t.Context()
	var st platformtest.MemStore
	st.SetRaw(BuiltinOverridesKey, []byte(`{"tracks":{"health":{"revision":4,"dispatch":{"launcher":"`+proto.ExternalLauncherPrefix+`0123456789abcdef0123456789abcdef","model":"bad model","effort":"nope","runtime":"codex","allow_external_adapters":true}}}}`))
	dp, rev, err := ReadBuiltin(ctx, &st, identity.SpaceHealth)
	if err != nil || rev != 4 || dp == nil {
		t.Fatalf("ReadBuiltin: dp=%+v rev=%d err=%v", dp, rev, err)
	}
	if dp.Launcher != "" || dp.Model != "" || dp.Effort != "" || dp.Runtime != "codex" || dp.ExternalAdapters != assistantwire.ExternalAdaptersUnset {
		t.Fatalf("sanitized dispatch leaked unsafe fields: %+v", dp)
	}
}

func TestIsClaudeStart(t *testing.T) {
	agentOf := func(l string) string {
		switch l {
		case "claude", "gw-claude", "work-claude":
			return "claude"
		case "codex", "gw-codex", "codex-wrap":
			return "codex"
		default:
			return ""
		}
	}
	fallbackClaude := func() string { return "claude" }
	fallbackCodex := func() string { return "codex" }
	projectCatalog := func(p assistantwire.StartParams) (assistantwire.StartParams, error) {
		switch p.Channel {
		case "anthropic-catalog":
			p.Runtime = "claude"
			p.Launcher = "claude-via-catalog"
			return p, nil
		case "openai-catalog":
			p.Runtime = "codex"
			p.Launcher = "codex-via-catalog"
			return p, nil
		case proto.NativeChannel("claude"):
			p.Runtime = "claude"
			p.Launcher = "claude"
			return p, nil
		case proto.NativeChannel("codex"):
			p.Runtime = "codex"
			p.Launcher = "codex"
			return p, nil
		default:
			return p, errors.New("unmapped")
		}
	}

	cases := []struct {
		name     string
		dp       *assistantwire.TrackDispatchDefaults
		project  func(assistantwire.StartParams) (assistantwire.StartParams, error)
		fallback func() string
		want     bool
	}{
		{
			name:     "nil dispatch claude fallback",
			dp:       nil,
			fallback: fallbackClaude,
			want:     true,
		},
		{
			name:     "nil dispatch codex fallback",
			dp:       nil,
			fallback: fallbackCodex,
			want:     false,
		},
		{
			name:     "effort-only falls back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Effort: "high"},
			fallback: fallbackClaude,
			want:     true,
		},
		{
			name:     "effort-only falls back to codex",
			dp:       &assistantwire.TrackDispatchDefaults{Effort: "high"},
			fallback: fallbackCodex,
			want:     false,
		},
		{
			name:     "codex launcher overrides claude fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Launcher: "codex"},
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "gw-claude launcher overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Launcher: "gw-claude"},
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "codex runtime overrides claude fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Runtime: "codex"},
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "claude runtime overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Runtime: "claude"},
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "channel-only native claude without projector overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.NativeChannel("claude")},
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "channel-only native claude with projector overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.NativeChannel("claude")},
			project:  projectCatalog,
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "channel-only native codex without projector does not fall back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.NativeChannel("codex")},
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "channel-only native agy without projector does not fall back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.NativeChannel("agy")},
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "channel-only shell claude overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.ShellChannel("work-claude")},
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "channel-only shell codex does not fall back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.ShellChannel("codex-wrap")},
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "channel-only single-launcher managed claude overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: "gw-claude"},
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "channel-only single-launcher managed codex does not fall back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: "gw-codex"},
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "channel-only catalog claude resolved via project overrides codex fallback",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: "anthropic-catalog"},
			project:  projectCatalog,
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "channel-only catalog codex resolved via project does not fall back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: "openai-catalog"},
			project:  projectCatalog,
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "channel-only unknown channel does not fall back to claude",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: "custom-non-claude"},
			project:  projectCatalog,
			fallback: fallbackClaude,
			want:     false,
		},
		{
			name:     "native claude channel takes precedence over stale codex launcher",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.NativeChannel("claude"), Launcher: "codex"},
			fallback: fallbackCodex,
			want:     true,
		},
		{
			name:     "native codex channel takes precedence over stale claude launcher",
			dp:       &assistantwire.TrackDispatchDefaults{Channel: proto.NativeChannel("codex"), Launcher: "claude"},
			fallback: fallbackClaude,
			want:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsClaudeStart(tc.dp, tc.project, agentOf, tc.fallback); got != tc.want {
				t.Fatalf("IsClaudeStart(%+v) = %v, want %v", tc.dp, got, tc.want)
			}
		})
	}
}

func TestHelpers(t *testing.T) {
	if got, err := NormalOverride(nil); err != nil || string(got) != "{}" {
		t.Fatalf("NormalOverride(nil) = %q, %v", got, err)
	}
	if err := RhythmsUnchanged([]byte(`{"rhythms":[{"title":"a"}]}`), []byte(`{"rhythms":[{"title":"b"}]}`)); err == nil {
		t.Fatal("RhythmsUnchanged accepted changed rhythms")
	}
	if err := RhythmsUnchanged([]byte(`{"rhythms":[{"title":"a"}]}`), []byte(`{"rhythms":[{"title":"a"}]}`)); err != nil {
		t.Fatalf("RhythmsUnchanged rejected identical rhythms: %v", err)
	}
	in := LaunchDefaults(&assistantwire.TrackDispatchDefaults{Launcher: "codex", Model: "gpt-5", Effort: "high", Runtime: "codex", Channel: "ch"})
	if in.Launcher != "codex" || in.Model != "gpt-5" || in.Effort != "high" || in.Runtime != "codex" || in.Channel != "ch" {
		t.Fatalf("LaunchDefaults = %+v", in)
	}
	if got := LaunchDefaults(nil); got != (assistantwire.LaunchDefaultsInput{}) {
		t.Fatalf("LaunchDefaults(nil) = %+v", got)
	}
}

func TestUpdateBuiltinStoreNil(t *testing.T) {
	ctx := context.Background()
	if status, err := UpdateBuiltin(ctx, nil, identity.SpaceHealth, 1, assistantwire.TrackChange{Revision: 2}); status != http.StatusConflict || !errors.Is(err, db.ErrTrackRevision) {
		t.Fatalf("nil store conflict: status=%d err=%v", status, err)
	}
	if status, err := UpdateBuiltin(ctx, nil, identity.SpaceHealth, 1, assistantwire.TrackChange{Revision: 1}); status != 0 || err != nil {
		t.Fatalf("nil store noop: status=%d err=%v", status, err)
	}
	if status, err := UpdateBuiltin(ctx, nil, identity.SpaceHealth, 1, assistantwire.TrackChange{
		Revision: 1, ConfigOverride: json.RawMessage(`{"dispatch":{"launcher":"codex"}}`),
	}); status != http.StatusServiceUnavailable || err == nil {
		t.Fatalf("nil store write: status=%d err=%v, want 503", status, err)
	}
}

func TestSupervisorPrivacyRequiresExplicitOverride(t *testing.T) {
	normal := func(c assistantwire.TrackKindConfig) (assistantwire.TrackKindConfig, error) { return c, nil }
	for raw, want := range map[string]bool{`{}`: false, `{"space_privacy":true}`: true, `{"space_privacy":false}`: false} {
		c, err := ApplyOverride(assistantwire.TrackKindConfig{}, []byte(raw), normal)
		if err != nil || c.SpacePrivacy != want {
			t.Fatalf("%s: privacy=%v err=%v", raw, c.SpacePrivacy, err)
		}
	}
}
