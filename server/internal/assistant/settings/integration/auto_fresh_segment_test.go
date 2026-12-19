package integration_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/segmentrotate"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestAutoFreshSegmentSettingsAPI(t *testing.T) {
	type setting struct {
		Enabled               bool   `json:"enabled"`
		IdleMinutes           int    `json:"idle_minutes"`
		IdleMinutesDefault    int    `json:"idle_minutes_default"`
		IdleMinutesMin        int    `json:"idle_minutes_min"`
		IdleMinutesMax        int    `json:"idle_minutes_max"`
		MinCompactions        int    `json:"min_compactions"`
		MinCompactionsDefault int    `json:"min_compactions_default"`
		MinCompactionsMax     int    `json:"min_compactions_max"`
		MaxItems              int    `json:"max_items"`
		MaxItemsDefault       int    `json:"max_items_default"`
		MaxItemsMax           int    `json:"max_items_max"`
		MaxTokens             *int64 `json:"max_tokens"`
		MaxTokensDefault      *int64 `json:"max_tokens_default"`
		MaxTokensMax          int64  `json:"max_tokens_max"`
	}
	store := &platformtest.MemStore{}
	hub := newTrustSettingsTestHub(assistant.Device{ID: "server", Online: true, Reachable: true})
	newService := func(file string) *assistant.Service {
		return assistant.New(assistant.Options{
			Hub: hub, Store: func() assistant.Store { return store },
			RepositoryConfig: file, Modules: []modapi.Module{}, Logf: t.Logf,
		})
	}
	s := newService("")
	request := func(method, body, manager, role string, want int) setting {
		t.Helper()
		r := httptest.NewRequestWithContext(t.Context(), method, "/api/v1/assistant", strings.NewReader(body))
		r.Header.Set(assistantwire.ManagerHeader, manager)
		r.Header.Set(assistant.RoleHeader, role)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s, want %d", method, body, w.Code, w.Body.String(), want)
		}
		if want != http.StatusOK {
			return setting{}
		}
		var view struct {
			Setting *setting `json:"auto_fresh_segment"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil || view.Setting == nil {
			t.Fatalf("missing setting in %s: %v", w.Body.String(), err)
		}
		return *view.Setting
	}
	get := func() setting { return request(http.MethodGet, "", "assistant", "full", http.StatusOK) }
	put := func(body string, status int) setting {
		return request(http.MethodPut, body, "assistant", "full", status)
	}
	initial := get()
	if initial.Enabled || initial.IdleMinutes != segmentrotate.DefaultIdleMinutes || initial.MinCompactions != segmentrotate.DefaultMinCompactions ||
		initial.IdleMinutes != initial.IdleMinutesDefault || initial.MinCompactions != initial.MinCompactionsDefault ||
		initial.IdleMinutesMin != segmentrotate.MinIdleMinutes || initial.IdleMinutesMax != segmentrotate.MaxIdleMinutes || initial.MinCompactionsMax != segmentrotate.MaxMinCompactions {
		t.Fatalf("wrong defaults or bounds: %+v", initial)
	}
	if initial.MaxItems != 1000 || initial.MaxItemsDefault != 1000 || initial.MaxItemsMax != 100000 ||
		initial.MaxTokens == nil || *initial.MaxTokens != 0 || initial.MaxTokensDefault == nil || *initial.MaxTokensDefault != 0 ||
		initial.MaxTokensMax != 10_000_000_000 {
		t.Errorf("missing or incorrect item/token defaults or bounds: %+v", initial)
	}
	for _, body := range []string{
		`null`, `{}`, `{"enabled":null}`, `{"enabled":"true"}`, `{"idle_minutes":0}`, `{"idle_minutes":10081}`, `{"min_compactions":1.5}`,
		`{"min_compactions":1001}`, `{"session_ids":["private-chat"]}`,
		`{"max_items":-1}`, `{"max_items":100001}`, `{"max_items":1.5}`,
		`{"max_tokens":-1}`, `{"max_tokens":10000000001}`, `{"max_tokens":1.5}`,
	} {
		put(`{"auto_fresh_segment":`+body+`}`, http.StatusBadRequest)
	}
	enable := `{"auto_fresh_segment":{"enabled":true}}`
	request(http.MethodPut, enable, "assistant", "readonly", http.StatusForbidden)
	request(http.MethodPut, enable, "another", "full", http.StatusForbidden)
	request(http.MethodPut, enable, "", "full", http.StatusBadRequest)
	if got := get(); !reflect.DeepEqual(got, initial) {
		t.Fatalf("a rejected write changed the settings: %+v", got)
	}

	file := filepath.Join(t.TempDir(), "manager.json")
	if err := os.WriteFile(file, []byte(`{"assistant":{"auto_fresh_segment":{"enabled":false,"idle_minutes":45,"min_compactions":7,"max_items":0,"session_ids":["lead-a","lead-b"],"exclude_session_ids":["lead-b"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s = newService(file)
	if got := get(); got.Enabled || got.IdleMinutes != 45 || got.MinCompactions != 7 {
		t.Fatalf("file values were not read: %+v", got)
	}
	put(`{"auto_fresh_segment":{"enabled":true,"min_compactions":0}}`, http.StatusBadRequest)
	if got := put(enable, http.StatusOK); !got.Enabled || got.IdleMinutes != 45 || got.MinCompactions != 7 {
		t.Fatalf("enabling changed unseen thresholds: %+v", got)
	}
	saved := put(`{"auto_fresh_segment":{"idle_minutes":1,"min_compactions":4}}`, http.StatusOK)
	s = newService(file)
	if got := get(); !reflect.DeepEqual(got, saved) || !got.Enabled || got.IdleMinutes != 1 || got.MinCompactions != 4 || got.MaxItems != 0 {
		t.Fatalf("settings after manager restart: %+v, save returned %+v", got, saved)
	}
	custom := put(`{"auto_fresh_segment":{"max_items":100000,"max_tokens":10000000000}}`, http.StatusOK)
	if custom.MaxItems != 100000 || custom.MaxTokens == nil || *custom.MaxTokens != 10_000_000_000 || custom.IdleMinutes != 1 || custom.MinCompactions != 4 {
		t.Fatalf("valid limits did not preserve previous edits: %+v", custom)
	}
	s = newService(file)
	if got := get(); !reflect.DeepEqual(got, custom) {
		t.Fatalf("custom limits did not survive manager restart: %+v", got)
	}
	put(`{"auto_fresh_segment":{"min_compactions":0,"max_items":0,"max_tokens":0}}`, http.StatusBadRequest)
	if got := get(); !reflect.DeepEqual(got, custom) {
		t.Fatalf("rejected limits overwrote the saved settings: %+v", got)
	}
	tokenOnly := put(`{"auto_fresh_segment":{"min_compactions":0,"max_items":0}}`, http.StatusOK)
	if tokenOnly.MaxItems != 0 || tokenOnly.MaxTokens == nil || *tokenOnly.MaxTokens != 10_000_000_000 {
		t.Fatalf("a partial write lost the enabled token check: %+v", tokenOnly)
	}
	reset := put(`{"auto_fresh_segment":{"idle_minutes":30,"min_compactions":3,"max_items":1000,"max_tokens":0}}`, http.StatusOK)
	if !reset.Enabled || reset.IdleMinutes != initial.IdleMinutes || reset.MinCompactions != initial.MinCompactions ||
		reset.MaxItems != initial.MaxItems || reset.MaxTokens == nil || *reset.MaxTokens != 0 {
		t.Fatalf("restoring thresholds changed the switch or missed defaults: %+v", reset)
	}
	off := put(`{"auto_fresh_segment":{"enabled":false}}`, http.StatusOK)
	reset.Enabled = false
	if !reflect.DeepEqual(off, reset) {
		t.Fatalf("switch off lost the restored thresholds: %+v", off)
	}
	if err := os.WriteFile(file, []byte(`{"assistant":{"auto_fresh_segment":{"enabled":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s = newService(file)
	if got := get(); !reflect.DeepEqual(got, off) {
		t.Fatalf("saved off did not survive restart with the feature enabled in the file: %+v", got)
	}
	off.IdleMinutes = 60
	if got := put(`{"auto_fresh_segment":{"enabled":null,"idle_minutes":60}}`, http.StatusOK); !reflect.DeepEqual(got, off) {
		t.Fatalf("null should inherit saved off while allowing other edits: %+v", got)
	}
}
