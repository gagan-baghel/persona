package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// The API fixture contributes the same declarative space kind as a real extension.
type apiTrackKinds struct{}

func (apiTrackKinds) DomainTrackKindsJSON(context.Context) (json.RawMessage, error) {
	return json.Marshal([]struct {
		ID        string                        `json:"id"`
		Title     string                        `json:"title"`
		Extension string                        `json:"extension"`
		Config    assistantwire.TrackKindConfig `json:"config"`
	}{{ID: "space", Title: "Space", Extension: "example-space-provider", Config: apiKindConfig()}})
}
func (apiTrackKinds) ConnectorTool(string) bool                                     { return false }
func (apiTrackKinds) AgentTools(context.Context, bool) ([]proto.Tool, []proto.Tool) { return nil, nil }
func (apiTrackKinds) CallTool(context.Context, string, string, string, json.RawMessage, bool) (proto.ToolResult, bool) {
	return proto.ToolResult{}, false
}
func (apiTrackKinds) ToolAccess(string) (bool, bool) { return false, false }
func (apiTrackKinds) AssistantSummary(context.Context, string, string) (string, bool) {
	return "", false
}
func (apiTrackKinds) AssistantLark(context.Context) (proto.AssistantLark, error) {
	return proto.AssistantLark{}, nil
}
func (apiTrackKinds) AnswerComputerElicit(context.Context, string, json.RawMessage) (map[string]any, error) {
	return nil, errors.New("not offered")
}
func (apiTrackKinds) RecordNodeSent(context.Context, string, json.RawMessage) (any, error) {
	return nil, errors.New("not offered")
}
func (apiTrackKinds) MailAttachment(context.Context, proto.MailAttachmentRequest) (proto.MailAttachment, error) {
	return proto.MailAttachment{}, errors.New("not offered")
}

func apiKindConfig() assistantwire.TrackKindConfig {
	return assistantwire.TrackKindConfig{
		Schema: assistantwire.TrackKindSchema, Template: "space", UserInstructions: "space_md", Context: "track",
		DefaultCategories: []string{}, TagFocus: []string{}, Rhythms: []assistantwire.TrackRhythm{},
		Attention:   assistantwire.TrackAttention{PushCap: "P0", DeepDefault: "quick", EnterMode: "none"},
		Supervision: "none", Usage: []assistantwire.TrackUsageRule{}, Assembly: "track", CaptureTarget: true,
		Channels: []string{"topics", "single"}, Sidebar: assistantwire.TrackSidebar{Group: "spaces"},
	}
}
func apiHasTrack(t *testing.T, s *assistant.Service, slug string) bool {
	t.Helper()
	w := serveReq(s, "full", http.MethodGet, "/api/v1/assistant/tracks", "")
	if w.Code != http.StatusOK {
		t.Fatalf("tracks: %d %s", w.Code, w.Body)
	}
	rows := decodeTrackJSON[assistantwire.Tracks](t, w.Body.Bytes())
	return slices.ContainsFunc(rows.Tracks, func(row assistantwire.Track) bool { return row.Slug == slug })
}

func decodeTrackJSON[T any](t *testing.T, b []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return v
}

// The tracks and kinds API (#13472): only the user writes; a built-in track or kind is never changed; a change is made
// against its revision; a kind defined in config gives a track the same as a built-in kind would; a kind newer than
// this manager is listed as disabled and its tracks are left out; the health space is unchanged.
func TestTracksAPI(t *testing.T) {
	st := newHealthTrackStore()
	seedDefaults(t, st)
	h := newDispatchSpyHub()
	s := newTestAssistant(t, h, st)
	s.SetExtensions(apiTrackKinds{})
	healthBefore := findTrack(t, s, "health")

	w := serveReq(s, "full", http.MethodGet, "/api/v1/assistant/track-kinds", "")
	kinds := decodeTrackJSON[assistantwire.TrackKinds](t, w.Body.Bytes())
	if w.Code != http.StatusOK || len(kinds.Kinds) != 3 || kinds.Kinds[0].Slug != "orchestration" || kinds.Kinds[1].Slug != "health" || kinds.Kinds[2].Slug != "space" ||
		!kinds.Kinds[0].Builtin || kinds.Kinds[2].Builtin || len(kinds.Kinds[0].Warnings) != 0 {
		t.Fatalf("built-in kinds: %d %s", w.Code, w.Body)
	}
	w = serveReq(s, "full", http.MethodGet, "/api/v1/assistant/tracks", "")
	tracks := decodeTrackJSON[assistantwire.Tracks](t, w.Body.Bytes())
	if w.Code != http.StatusOK || len(tracks.Tracks) != 1 || tracks.Tracks[0].Slug != "health" || !tracks.Tracks[0].Builtin ||
		tracks.Tracks[0].Config.Template != "health" || !slices.Equal(tracks.Tracks[0].Config.DefaultCategories, []string{"health"}) {
		t.Fatalf("tracks: %d %s", w.Code, w.Body)
	}

	// Only the user writes.
	for _, req := range [][3]string{
		{http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-plain","kind":"space","title":"QA plain"}`},
		{http.MethodPut, "/api/v1/assistant/spaces/qa-plain/supervisor", `{"conversation_id":"lead"}`},
		{http.MethodPut, "/api/v1/assistant/tracks/qa-plain", `{"revision":1,"title":"x"}`},
		{http.MethodPost, "/api/v1/assistant/track-kinds", `{"slug":"qa-kind","title":"QA","config":{}}`},
		{http.MethodPut, "/api/v1/assistant/track-kinds/qa-kind", `{"revision":1}`},
	} {
		if w := serveReq(s, "scoped", req[0], req[1], req[2]); w.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d, want 403", req[0], req[1], w.Code)
		}
	}

	// A track of a built-in kind takes the kind's template and categories.
	w = serveReq(s, "full", http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-plain","kind":"space","title":"QA plain","icon":"leaf"}`)
	plain := decodeTrackJSON[assistantwire.Track](t, w.Body.Bytes())
	if w.Code != http.StatusCreated || plain.Template != "space" || len(plain.DefaultCategories) != 0 || plain.Revision != 1 ||
		plain.Config.UserInstructions != "space_md" || !plain.Config.CaptureTarget {
		t.Fatalf("create qa-plain: %d %s", w.Code, w.Body)
	}
	if w := serveReq(s, "full", http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-plain","kind":"space","title":"Again"}`); w.Code != http.StatusConflict {
		t.Errorf("duplicate space: %d, want 409", w.Code)
	}
	for _, body := range []string{
		`{"slug":"health","kind":"space","title":"Health again"}`,
		`{"slug":"Bad Slug","kind":"space","title":"x"}`,
		`{"slug":"qa-x","kind":"nowhere","title":"x"}`,
		`{"slug":"qa-x","kind":"space","title":""}`,
		`{"slug":"qa-x","kind":"space","title":"x","icon":"heart.fill"}`,
		`{"slug":"qa-x","kind":"space","title":"x","default_categories":["passwords"]}`,
		`{"slug":"qa-x","kind":"space","title":"x","config_override":{"supervision":"unknown"}}`,
		`{"slug":"qa-x","kind":"space","title":"x","config_override":{"usage":[{"scene":"elsewhere","category":"*","rule":"allow"}]}}`,
		`{"slug":"qa-x","kind":"space","title":"x","later":true}`,
	} {
		if w := serveReq(s, "full", http.MethodPost, "/api/v1/assistant/tracks", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", body, w.Code)
		}
	}

	// Changes go against the revision; the built-in track is never changed.
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/health", `{"revision":1,"title":"Mine"}`); w.Code != http.StatusForbidden {
		t.Errorf("change health: %d, want 403", w.Code)
	}
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/qa-none", `{"revision":1,"title":"x"}`); w.Code != http.StatusNotFound {
		t.Errorf("change an unknown track: %d, want 404", w.Code)
	}
	w = serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/qa-plain", `{"revision":1,"title":"QA plain renamed","archived":true}`)
	plain = decodeTrackJSON[assistantwire.Track](t, w.Body.Bytes())
	if w.Code != http.StatusOK || plain.Title != "QA plain renamed" || !plain.Archived || plain.Revision != 2 {
		t.Fatalf("change qa-plain: %d %s", w.Code, w.Body)
	}
	if !findTrack(t, s, "qa-plain").Archived {
		t.Error("an archived track is no longer one to name")
	}
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/qa-plain", `{"revision":1,"title":"Stale"}`); w.Code != http.StatusConflict {
		t.Errorf("a stale change: %d, want 409", w.Code)
	}
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/tracks/qa-plain", `{"revision":2,"archived":false}`); w.Code != http.StatusOK || findTrack(t, s, "qa-plain").Archived {
		t.Errorf("unarchive: %d %s", w.Code, w.Body)
	}

	// A kind in config: a finance space with a weekly rhythm and a stricter lock screen.
	cfg := apiKindConfig()
	cfg.DefaultCategories = []string{"finance"}
	cfg.Rhythms = []assistantwire.TrackRhythm{{Title: "Weekly review", Cron: "0 9 * * 1", Prompt: "Review the week's spending", TopicPolicy: "continue", Enabled: true}}
	cfg.Usage = []assistantwire.TrackUsageRule{{Scene: "lock_screen", Category: "*", Rule: "redact"}}
	body, _ := json.Marshal(assistantwire.TrackKindCreate{Slug: "qa-kind", Title: "QA finance kind", Config: cfg})
	if w := serveReq(s, "full", http.MethodPost, "/api/v1/assistant/track-kinds", string(body)); w.Code != http.StatusCreated {
		t.Fatalf("create qa-kind: %d %s", w.Code, w.Body)
	}
	for _, bad := range []assistantwire.TrackKindCreate{
		{Slug: "space", Title: "Mine", Config: apiKindConfig()},
		{Slug: "qa-kind", Title: "Again", Config: apiKindConfig()},
		{Slug: "qa-loose", Title: "Loose", Config: func() assistantwire.TrackKindConfig {
			c := apiKindConfig()
			c.Usage = []assistantwire.TrackUsageRule{{Scene: "others", Category: "finance", Rule: "allow"}}
			return c
		}()},
		{Slug: "qa-loose-kb", Title: "Loose KB", Config: func() assistantwire.TrackKindConfig {
			c := apiKindConfig()
			c.Usage = []assistantwire.TrackUsageRule{{Scene: "kb_write", Category: "*", Rule: "allow"}}
			return c
		}()},
	} {
		b, _ := json.Marshal(bad)
		if w := serveReq(s, "full", http.MethodPost, "/api/v1/assistant/track-kinds", string(b)); w.Code != http.StatusBadRequest && w.Code != http.StatusConflict {
			t.Errorf("kind %s: %d, want 400 or 409", bad.Slug, w.Code)
		}
	}
	w = serveReq(s, "full", http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-finance","kind":"qa-kind","title":"QA finance"}`)
	fin := decodeTrackJSON[assistantwire.Track](t, w.Body.Bytes())
	if w.Code != http.StatusCreated || !slices.Equal(fin.DefaultCategories, []string{"finance"}) || len(fin.Config.Rhythms) != 1 ||
		fin.Template != "space" {
		t.Fatalf("create qa-finance: %d %s", w.Code, w.Body)
	}

	// Kind changes go against the revision; a built-in kind is never changed; a change may not leave a track invalid.
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/track-kinds/space", `{"revision":1,"title":"Mine"}`); w.Code != http.StatusForbidden {
		t.Errorf("change a built-in kind: %d, want 403", w.Code)
	}
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/track-kinds/qa-kind", `{"revision":2,"title":"Stale"}`); w.Code != http.StatusConflict {
		t.Errorf("a stale kind change: %d, want 409", w.Code)
	}
	if w := serveReq(s, "full", http.MethodPut, "/api/v1/assistant/track-kinds/qa-kind", `{"revision":1,"title":"QA finance kind 2"}`); w.Code != http.StatusOK {
		t.Errorf("rename qa-kind: %d %s", w.Code, w.Body)
	}

	// A kind whose config is newer than this manager is disabled; its tracks are left out (and strict).
	st.mu.Lock()
	st.kinds = append(st.kinds, db.TrackKind{Slug: "qa-later", Title: "Later", Config: []byte(`{"schema": 2, "future": true}`), Revision: 1})
	st.tracks = append(st.tracks, db.Track{Slug: "qa-later-track", Kind: "qa-later", Template: "space", Revision: 1})
	st.mu.Unlock()
	s = newTestAssistant(t, h, st)
	s.SetExtensions(apiTrackKinds{})
	w = serveReq(s, "full", http.MethodGet, "/api/v1/assistant/track-kinds", "")
	kinds = decodeTrackJSON[assistantwire.TrackKinds](t, w.Body.Bytes())
	if k := kinds.Kinds[len(kinds.Kinds)-1]; k.Slug != "qa-later" || k.Disabled != "schema" {
		t.Errorf("the newer kind: %+v", k)
	}
	if apiHasTrack(t, s, "qa-later-track") {
		t.Error("a track of a disabled kind is left out, and strict")
	}
	if w := serveReq(s, "full", http.MethodPost, "/api/v1/assistant/tracks", `{"slug":"qa-y","kind":"qa-later","title":"y"}`); w.Code != http.StatusBadRequest {
		t.Errorf("a track of a disabled kind: %d, want 400", w.Code)
	}

	// The health space is unchanged.
	healthAfter := findTrack(t, s, "health")
	if !reflect.DeepEqual(healthBefore, healthAfter) {
		t.Errorf("health changed: %+v -> %+v", healthBefore, healthAfter)
	}
}
