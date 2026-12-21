package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The terminal cooldown term is readable and configurable through the model-config route, bounded to [1m, 2h].
// The added enabled/match/notify fields default to on/strict/on and round-trip with old {"cooldown":"..."} payloads.
func TestTerminalCooldownRouteGetPutValidation(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, newMemStoreL3()) // ModelConfigRoutes registers the cooldown routes too

	rec := httptest.NewRecorder()
	s.host.(*serviceHost).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/model-config/terminal-cooldown", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET = %d %s", rec.Code, rec.Body.String())
	}
	var got struct {
		Cooldown        string `json:"cooldown"`
		CooldownSeconds int64  `json:"cooldown_seconds"`
		Enabled         bool   `json:"enabled"`
		Match           string `json:"match"`
		Notify          bool   `json:"notify"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Cooldown != ModelTerminalCooldownDefault.String() || got.CooldownSeconds != int64(ModelTerminalCooldownDefault/time.Second) {
		t.Fatalf("default cooldown = %+v, want 15m0s / 900", got)
	}
	if !got.Enabled || got.Match != terminalCooldownMatchStrict || !got.Notify {
		t.Fatalf("default switches = enabled=%v match=%q notify=%v, want true/strict/true", got.Enabled, got.Match, got.Notify)
	}

	put := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, "/api/v1/model-config/terminal-cooldown", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.host.(*serviceHost).ServeHTTP(rec, r)
		return rec
	}
	if rec := put(`{"cooldown":"30m"}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT 30m = %d %s", rec.Code, rec.Body.String())
	}
	if d := s.terminalCooldownDuration(t.Context()); d != 30*time.Minute {
		t.Fatalf("resolved term = %s, want 30m", d)
	}
	if s.terminalCooldown.Cooldown != 30*time.Minute {
		t.Fatalf("book term = %s, want 30m", s.terminalCooldown.Cooldown)
	}
	for _, bad := range []string{`{"cooldown":"nope"}`, `{"cooldown":"10s"}`, `{"cooldown":"3h"}`, `{"cooldown":42}`} {
		if rec := put(bad); rec.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s = %d, want 400", bad, rec.Code)
		}
	}
}

// The new switch fields persist, resolve into the book, and survive a partial PUT from an old client: sending only
// cooldown must not reset enabled/match/notify the owner already chose.
func TestTerminalCooldownRouteSwitchFieldsAndLegacyMerge(t *testing.T) {
	f := newFakeHub().withMachine()
	s := newServiceOn(t, f, newMemStoreL3())
	put := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPut, "/api/v1/model-config/terminal-cooldown", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.host.(*serviceHost).ServeHTTP(rec, r)
		return rec
	}
	get := func() map[string]any {
		rec := httptest.NewRecorder()
		s.host.(*serviceHost).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/model-config/terminal-cooldown", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET = %d %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	rec := put(`{"enabled":false,"match":"broad","notify":false}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT switches = %d %s", rec.Code, rec.Body.String())
	}
	body := get()
	if body["enabled"] != false || body["match"] != "broad" || body["notify"] != false {
		t.Fatalf("GET after switch PUT = %v", body)
	}
	if s.terminalCooldown.Enabled() {
		t.Fatal("book must be disabled after PUT enabled=false")
	}

	// Old-client partial update: only the duration changes; the three switches persist.
	if rec := put(`{"cooldown":"1h"}`); rec.Code != http.StatusOK {
		t.Fatalf("legacy partial PUT = %d %s", rec.Code, rec.Body.String())
	}
	body = get()
	if body["cooldown"] != "1h0m0s" || body["enabled"] != false || body["match"] != "broad" || body["notify"] != false {
		t.Fatalf("GET after legacy PUT lost switches: %v", body)
	}

	// Re-enable through the same route; the book releases its gate.
	if rec := put(`{"enabled":true,"match":"strict","notify":true}`); rec.Code != http.StatusOK {
		t.Fatalf("PUT re-enable = %d %s", rec.Code, rec.Body.String())
	}
	if !s.terminalCooldown.Enabled() {
		t.Fatal("book must be enabled after PUT enabled=true")
	}

	// Unknown match and unknown fields are rejected.
	if rec := put(`{"match":"everything"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT bad match = %d, want 400", rec.Code)
	}
	if rec := put(`{"bogus":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT unknown field = %d, want 400 (DisallowUnknownFields)", rec.Code)
	}
}
