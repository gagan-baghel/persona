package inboxcontext

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

func decodeJSONBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal body %q: %v", rec.Body.String(), err)
	}
	return body
}

func TestWriteDraftQuickError(t *testing.T) {
	sentinel := errors.New("boom")
	unconfErr := i18n.Err("assistant-inbox.draft_no_model")
	for _, tc := range []struct {
		name                                                         string
		noItem, policyDenied, stale, unconfigured, withheld, blocked bool
		wantStatus                                                   int
		wantCode                                                     string
	}{
		{"not found", true, false, false, false, false, false, http.StatusNotFound, "not_found"},
		{"policy denied", false, true, false, false, false, false, http.StatusForbidden, "forbidden"},
		{"stale", false, false, true, false, false, false, http.StatusConflict, "conflict"},
		{"model unconfigured", false, false, false, true, false, false, http.StatusServiceUnavailable, assistantwire.CodeModelUnavailable},
		{"withheld", false, false, false, false, true, false, http.StatusUnprocessableEntity, "draft_withheld"},
		{"policy blocked", false, false, false, false, false, true, http.StatusUnprocessableEntity, assistantwire.CodeInboxReplyPolicyBlocked},
		{"fallback", false, false, false, false, false, false, http.StatusBadGateway, "internal"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			WriteDraftQuickError(rec, sentinel, tc.noItem, tc.policyDenied, tc.stale, tc.unconfigured, tc.withheld, tc.blocked, unconfErr)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			body := decodeJSONBody(t, rec)
			gotCode, _ := body["code"].(string)
			if gotCode != tc.wantCode {
				t.Fatalf("code = %q, want %q (%s)", gotCode, tc.wantCode, rec.Body.String())
			}
		})
	}
}

func TestWriteReplyCodedError(t *testing.T) {
	rec := httptest.NewRecorder()
	if WriteReplyCodedError(rec, false, false, false, false, false) {
		t.Fatal("expected false when no coded error flag is set")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("unexpected body written: %s", rec.Body.String())
	}

	for _, tc := range []struct {
		name                                                       string
		invalidSender, senderChanged, mailChanged, dismissed, done bool
		wantStatus                                                 int
	}{
		{"invalid sender", true, false, false, false, false, http.StatusBadRequest},
		{"sender changed", false, true, false, false, false, http.StatusConflict},
		{"mail target changed", false, false, true, false, false, http.StatusConflict},
		{"draft dismissed", false, false, false, true, false, http.StatusConflict},
		{"item done", false, false, false, false, true, http.StatusConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if !WriteReplyCodedError(rec, tc.invalidSender, tc.senderChanged, tc.mailChanged, tc.dismissed, tc.done) {
				t.Fatal("expected true")
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tc.wantStatus)
			}
			body := decodeJSONBody(t, rec)
			if body["retryable"] != false || body["delivered"] != "none" || body["code"] == "" || body["error"] == "" {
				t.Fatalf("unexpected payload: %+v", body)
			}
		})
	}
}

func TestWriteSimpleInboxErrors(t *testing.T) {
	sentinel := errors.New("upstream error")

	t.Run("set done", func(t *testing.T) {
		for _, tc := range []struct {
			noItem     bool
			wantStatus int
		}{
			{true, http.StatusNotFound},
			{false, http.StatusInternalServerError},
		} {
			rec := httptest.NewRecorder()
			WriteSetInboxDoneError(rec, sentinel, tc.noItem)
			if rec.Code != tc.wantStatus {
				t.Fatalf("noItem=%v: status=%d want=%d", tc.noItem, rec.Code, tc.wantStatus)
			}
		}
	})

	t.Run("doc status", func(t *testing.T) {
		for _, tc := range []struct {
			noItem, noDocRow bool
			wantStatus       int
		}{
			{true, false, http.StatusNotFound},
			{false, true, http.StatusBadRequest},
			{false, false, http.StatusBadGateway},
		} {
			rec := httptest.NewRecorder()
			WriteDocStatusError(rec, sentinel, tc.noItem, tc.noDocRow)
			if rec.Code != tc.wantStatus {
				t.Fatalf("noItem=%v noDocRow=%v: status=%d want=%d", tc.noItem, tc.noDocRow, rec.Code, tc.wantStatus)
			}
		}
	})

	t.Run("reply fallback", func(t *testing.T) {
		for _, tc := range []struct {
			noItem, answerOnly bool
			wantStatus         int
		}{
			{true, false, http.StatusNotFound},
			{false, true, http.StatusForbidden},
			{false, false, http.StatusBadGateway},
		} {
			rec := httptest.NewRecorder()
			WriteReplyFallbackError(rec, sentinel, tc.noItem, tc.answerOnly)
			if rec.Code != tc.wantStatus {
				t.Fatalf("noItem=%v answerOnly=%v: status=%d want=%d", tc.noItem, tc.answerOnly, rec.Code, tc.wantStatus)
			}
		}
	})

	t.Run("refresh", func(t *testing.T) {
		rec := httptest.NewRecorder()
		WriteInboxRefreshError(rec, sentinel)
		if rec.Code != http.StatusBadGateway {
			t.Fatalf("status = %d, want 502", rec.Code)
		}
		body := decodeJSONBody(t, rec)
		if body["code"] != assistantwire.CodeInboxRefreshFailed || body["retryable"] != true || body["detail"] != sentinel.Error() {
			t.Fatalf("unexpected refresh error body: %+v", body)
		}
	})
}
