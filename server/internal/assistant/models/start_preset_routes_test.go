package models

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// GET /api/v1/assistant/worker-presets lists runnable presets and marks failed launcher health checks.
func TestWorkerPresetsRoute(t *testing.T) {
	s, _ := defaultsHubSR(t)
	ctx := t.Context()
	const path = "/api/v1/assistant/worker-presets?machine="
	saveTiersSR(t, s, map[string]ModelTier{
		"deep":      {Launcher: "gateway", Model: "gw-deep", Effort: "high", Description: "the deep one"},
		"elsewhere": {Launcher: "other", Model: "o-1"}, // l4's launcher, not box's
		"plain":     {Launcher: "claude", Model: "claude-plain"},
	})
	resets := time.Now().Add(2 * time.Hour)
	s.RecordHealth(ctx, "box", "gateway", HealthResult{Err: "usage limit reached", Source: HealthSourceSession,
		Kind: ErrKindUsageLimit, ResetsAt: &resets})

	presets := func() map[string]WorkerPreset {
		t.Helper()
		rec := request(s, http.MethodGet, path+"box", "")
		var body struct {
			Presets []WorkerPreset `json:"presets"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil {
			t.Fatalf("code %d: %s", rec.Code, rec.Body.String())
		}
		byName := map[string]WorkerPreset{}
		for _, p := range body.Presets {
			byName[p.Name] = p
		}
		return byName
	}
	got := presets()
	if len(got) != 2 { // "elsewhere" is unavailable on box and Labs is off by default.
		t.Fatalf("presets = %+v", got)
	}
	deep, plain := got["deep"], got["plain"]
	if deep.Launcher != "gateway" || deep.Model != "gw-deep" || deep.Effort != "high" || !deep.Unavailable {
		t.Fatalf("deep = %+v", deep)
	}
	if plain.Launcher != "claude" || plain.Unavailable {
		t.Fatalf("plain = %+v", plain)
	}

	if rec := request(s, http.MethodGet, path+"nope", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown machine: code %d", rec.Code)
	}

	if err := s.host.Store().PutSetting(ctx, ModelProfileStateKey, ModelProfileState{}); err != nil {
		t.Fatal(err)
	}
	if rec := request(s, http.MethodGet, path+"box", ""); rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"presets":[]}` {
		t.Fatalf("no profile with Labs off: %d %s", rec.Code, rec.Body.String())
	}
	setCollaborationRoles(t, s, true)
	if got := presets(); got["dev"].Launcher == "" || got[SuperviseRole].Launcher == "" {
		t.Fatalf("standalone presets = %+v", got)
	}
}
