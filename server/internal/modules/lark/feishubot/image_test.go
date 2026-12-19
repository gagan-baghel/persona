package feishubot

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/botcard"
)

func TestUploadImageSuccess(t *testing.T) {
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	c, _, hits, _ := retryAPIClient(t, func(w http.ResponseWriter, r *http.Request, _ *atomic.Int32) {
		if r.Method != http.MethodPost || r.URL.Path != "/open-apis/im/v1/images" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("unexpected upload request: %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("bad multipart form: %v", err)
			return
		}
		defer r.MultipartForm.RemoveAll()
		if got := r.FormValue("image_type"); got != "message" {
			t.Errorf("image_type = %q, want message", got)
		}
		f, hdr, err := r.FormFile("image")
		if err != nil {
			t.Errorf("missing image form field: %v", err)
			return
		}
		defer f.Close()
		gotBytes, err := io.ReadAll(f)
		if err != nil || !bytes.Equal(gotBytes, pngBytes) {
			t.Errorf("uploaded bytes mismatch: len=%d err=%v", len(gotBytes), err)
		}
		if hdr.Filename != "dashboard.png" {
			t.Errorf("filename = %q, want dashboard.png", hdr.Filename)
		}
		okJSON(w, map[string]any{"code": 0, "data": map[string]string{"image_key": "img_v3_029a_valid"}})
	})

	key, err := c.UploadImage(t.Context(), "/tmp/nested/dashboard.fakeext", pngBytes)
	if err != nil || key != "img_v3_029a_valid" || hits.Load() != 1 {
		t.Fatalf("UploadImage = (%q, %v) hits=%d, want img_v3_029a_valid", key, err, hits.Load())
	}
}

func TestUploadImageValidationAndPermissionFailure(t *testing.T) {
	c, _, hits, _ := retryAPIClient(t, func(w http.ResponseWriter, r *http.Request, _ *atomic.Int32) {
		okJSON(w, map[string]any{"code": 99991672, "msg": "missing im:resource scope"})
	})

	// Reject unsupported MIME locally before making any network call.
	if _, err := c.UploadImage(t.Context(), "evil.svg", []byte(`<svg onload="alert(1)"/>`)); err == nil {
		t.Fatal("expected SVG upload to be rejected locally")
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for invalid MIME, got %d", hits.Load())
	}

	// Reject oversized image locally before making any network call.
	oversize := make([]byte, botcard.MaxUploadImageBytes+1)
	copy(oversize, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	if _, err := c.UploadImage(t.Context(), "huge.png", oversize); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for oversize PNG, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP calls for oversize image, got %d", hits.Load())
	}

	// Valid PNG encountering missing im:resource permission surfaces APIError.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0}
	_, err := c.UploadImage(t.Context(), "ui.png", pngBytes)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 99991672 {
		t.Fatalf("expected APIError 99991672, got %v", err)
	}
}
