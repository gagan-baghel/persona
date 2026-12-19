package routinecheck

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestOwnDeviceRequest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		headers map[string]string
		want    bool
	}{
		{
			name:    "signed-in full device",
			headers: map[string]string{assistantwire.RoleHeader: "full", assistantwire.PersonHeader: "1"},
			want:    true,
		},
		{
			name:    "master token without person header",
			headers: map[string]string{assistantwire.RoleHeader: "full"},
			want:    false,
		},
		{
			name:    "full role with person=0",
			headers: map[string]string{assistantwire.RoleHeader: "full", assistantwire.PersonHeader: "0"},
			want:    false,
		},
		{
			name:    "extension header alongside full role and person header",
			headers: map[string]string{assistantwire.RoleHeader: "full", assistantwire.PersonHeader: "1", assistantwire.ExtensionHeader: "ext-1"},
			want:    false,
		},
		{
			name:    "extension role",
			headers: map[string]string{assistantwire.RoleHeader: "extension", assistantwire.ExtensionHeader: "ext-1"},
			want:    false,
		},
		{
			name:    "answer-only device",
			headers: map[string]string{assistantwire.RoleHeader: "answer", assistantwire.PersonHeader: "1"},
			want:    false,
		},
		{
			name:    "readonly session",
			headers: map[string]string{assistantwire.RoleHeader: "readonly"},
			want:    false,
		},
		{
			name:    "scoped device",
			headers: map[string]string{assistantwire.RoleHeader: "scoped"},
			want:    false,
		},
		{
			name:    "no hub headers (fail closed)",
			headers: map[string]string{},
			want:    false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/tasks", nil)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}
			if got := OwnDeviceRequest(req); got != tc.want {
				t.Fatalf("OwnDeviceRequest(%v) = %v, want %v", tc.headers, got, tc.want)
			}
		})
	}
	if OwnDeviceRequest(nil) {
		t.Fatal("OwnDeviceRequest(nil) = true, want false")
	}
}

func TestRefuseWrite(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ownDevice   bool
		nextPresent bool
		sameAsPrev  bool
		wantRefused bool
	}{
		{name: "non-device adds run_if", nextPresent: true, sameAsPrev: false, wantRefused: true},
		{name: "non-device keeps identical run_if", nextPresent: true, sameAsPrev: true, wantRefused: false},
		{name: "non-device clears run_if", nextPresent: false, sameAsPrev: false, wantRefused: false},
		{name: "non-device leaves nil run_if nil", nextPresent: false, sameAsPrev: true, wantRefused: false},
		{name: "own device adds or changes run_if", ownDevice: true, nextPresent: true, sameAsPrev: false, wantRefused: false},
		{name: "own device keeps identical run_if", ownDevice: true, nextPresent: true, sameAsPrev: true, wantRefused: false},
		{name: "own device clears run_if", ownDevice: true, nextPresent: false, sameAsPrev: false, wantRefused: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPut, "/api/v1/assistant/tasks/daily", nil)
			req.Header.Set(assistantwire.RoleHeader, "full")
			if tc.ownDevice {
				req.Header.Set(assistantwire.PersonHeader, "1")
			}
			rec := httptest.NewRecorder()
			got := RefuseWrite(rec, req, tc.nextPresent, tc.sameAsPrev)
			if got != tc.wantRefused {
				t.Fatalf("RefuseWrite = %v, want %v (status=%d body=%s)", got, tc.wantRefused, rec.Code, rec.Body.String())
			}
			if !tc.wantRefused {
				if rec.Body.Len() != 0 {
					t.Fatalf("allowed call wrote body: %s", rec.Body.String())
				}
				return
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("unmarshal 403 body: %v (%s)", err, rec.Body.String())
			}
			if rec.Code != http.StatusForbidden || body["code"] != CodeNeedsDevice {
				t.Fatalf("refused response = %d %v, want 403 %q", rec.Code, body, CodeNeedsDevice)
			}
		})
	}
}
