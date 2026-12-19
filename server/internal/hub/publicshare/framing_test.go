package publicshare

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestShareHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	ShareHeaders(w)
	for key, want := range map[string]string{
		"Cache-Control":                "no-store",
		"X-Content-Type-Options":       "nosniff",
		"Referrer-Policy":              "no-referrer",
		"X-Robots-Tag":                 "noindex, noarchive, nofollow",
		"Content-Security-Policy":      ShareCSP,
		"Cross-Origin-Resource-Policy": "same-origin",
		"X-Frame-Options":              "DENY",
	} {
		if got := w.Header().Get(key); got != want {
			t.Fatalf("%s = %q, want %q", key, got, want)
		}
	}
}

func TestShareNotFound(t *testing.T) {
	w := httptest.NewRecorder()
	ShareNotFound(w)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", w.Code)
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q", ct)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "not_found" || body["error"] == "" {
		t.Fatalf("unexpected 404 body: %v", body)
	}
}

func TestShareErrorKey(t *testing.T) {
	cases := map[string]string{
		"owner_enrollment_required":   "sharing.enrollment_required",
		"source_unsupported":          "sharing.source_unsupported",
		"source_incomplete":           "sharing.source_unsupported",
		proto.CodeNodeOutdated:        "sharing.node_outdated",
		devicewire.CodeMachineOffline: "sharing.machine_offline",
		"mesh_machine_unsupported":    "sharing.mesh_machine_unsupported",
		"manager_owner_unbound":       "sharing.manager_owner_unbound",
		"empty_after_filter":          "sharing.empty_after_filter",
		"conversation_cleared":        "sharing.conversation_cleared",
		"conversation_archived":       "sharing.conversation_archived",
		"not_found":                   "sharing.not_found",
		"some_unknown_code":           "sharing.unavailable",
	}
	for code, want := range cases {
		if got := ShareErrorKey(code); got != want {
			t.Fatalf("ShareErrorKey(%q) = %q, want %q", code, got, want)
		}
	}
}
