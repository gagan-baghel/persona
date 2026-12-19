//go:build !assistant_shard || assistant_conversation

package assistant

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestAutoFreshSegmentSettingsCatalogAndStaleApproval(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	ctx := t.Context()
	o := s.autoFreshSegmentSetting([]string{"get", "set"})
	if o.Key != "assistant.auto_fresh_segment" || o.Title == "" || o.Value == "" {
		t.Fatalf("missing catalog description: %+v", o.Setting)
	}
	if got, err := o.get(ctx); err != nil || got != `{"enabled":false,"idle_minutes":30,"min_compactions":3,"max_items":1000,"max_tokens":0}` {
		t.Fatalf("get = %q, %v", got, err)
	}
	file := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(file, []byte(`{"assistant":{"auto_fresh_segment":{"max_items":0,"session_ids":["lead-a","lead-b"],"exclude_session_ids":["lead-b"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s.repositoryConfig = file
	change, err := o.set(ctx, json.RawMessage(`{"enabled":true,"idle_minutes":60,"max_items":850,"max_tokens":250000}`))
	if err != nil || !strings.Contains(change.card("en"), "850 history entries") || !strings.Contains(change.card("en"), "250000 tokens") || s.autoFreshSegmentPolicy().Enabled() {
		t.Fatalf("preparing an approval changed the policy or failed: %v", err)
	}
	setSettings(t, s, func(v *Settings) { v.AutoFreshSegment = &assistantwire.AutoFreshSegmentPatch{IdleMinutes: new(20)} })
	if _, err := change.apply(ctx); err == nil || s.autoFreshSegmentPolicy().Enabled() {
		t.Fatalf("outdated approval was applied: %v", err)
	}
	change, err = o.set(ctx, json.RawMessage(`{"enabled":true,"idle_minutes":60}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := change.apply(ctx); err != nil {
		t.Fatal(err)
	}
	if p := s.autoFreshSegmentPolicy(); !p.Enabled() || p.IdleMinutes() != 60 || p.MaxItems() != 0 ||
		!p.AllowsSession("lead-a", false, false) || p.AllowsSession("lead-b", true, true) {
		t.Fatalf("approved change did not reach the policy or preserve file overrides: %+v", p)
	}
}
