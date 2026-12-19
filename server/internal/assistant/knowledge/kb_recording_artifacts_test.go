package knowledge

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestStoredArtifactsCoreReadRoutesAndMediaMarkdown(t *testing.T) {
	now := time.Date(2026, 11, 10, 14, 0, 0, 0, time.UTC)
	recID := "44444444-4444-4444-8444-444444444444"
	missingID := "77777777-7777-4777-8777-777777777777"

	f := newFakeHub()
	c := newKBService(t, f)
	e := kbEng(t, c)

	// Seed a meeting recording with one shared document artifact and one chat image artifact.
	core, rid := kb.RecordingCore(e), recordingwire.ID(recID)
	r := &recordingwire.Recording{
		ID:        rid,
		Revision:  1,
		StartedAt: now,
		Duration:  60,
		Language:  "en-US",
		Device:    recordingwire.DeviceLark,
		Title:     "Q3 Performance Review",
		Complete:  true,
		Kind:      recordingwire.RecordingMeeting,
		Segments:  1,
		Updated:   now,
	}
	r.Name = core.RecordingName(r)
	if err := core.CommitRecording(r, []kb.RecordingSegment{{Start: 0, End: 5, Text: "Reviewing Q3 metrics."}}); err != nil {
		t.Fatal(err)
	}

	imgBytes := []byte("\x89PNG\r\n\x1a\nfake-chat-image-bytes")
	book := recordingwire.ArtifactBook{
		Next: 3,
		Rev:  2,
		Artifacts: []recordingwire.StoredArtifact{
			{
				N:       1,
				ID:      "share:sh_perf",
				Kind:    recordingwire.ArtifactDoc,
				Source:  recordingwire.ArtifactSourceMagicShare,
				At:      8,
				Sharer:  "Alice",
				ShareID: "sh_perf",
				Title:   "Q3 Performance Report",
				URL:     "https://docs.example.com/docx/perf",
				Content: "P99 latency dropped 55% after cache rollout.",
				AddedAt: now,
			},
			{
				N:        2,
				ID:       "chat_img:om1:img1",
				Kind:     recordingwire.ArtifactImage,
				Source:   recordingwire.ArtifactSourceChat,
				At:       16,
				Sharer:   "Bob",
				Title:    "Latency Chart",
				Caption:  "Before and after cache deploy",
				HasImage: true,
				Mime:     recordingwire.PhotoPNG,
				Width:    16,
				Height:   12,
				AddedAt:  now,
			},
		},
	}
	files := core.Locks().Files
	files.Lock()
	attDir := core.Path(rid, recordingwire.DirAttachments)
	if err := os.MkdirAll(attDir, 0o700); err != nil {
		files.Unlock()
		t.Fatal(err)
	}
	if err := core.WriteDurable(filepath.Join(attDir, book.Artifacts[1].FileName()), imgBytes); err != nil {
		files.Unlock()
		t.Fatal(err)
	}
	if err := core.PutArtifactBook(rid, &book, now, core.Zone()); err != nil {
		files.Unlock()
		t.Fatal(err)
	}
	files.Unlock()

	get := func(path, role string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if role != "" {
			req.Header.Set(assistantwire.RoleHeader, role)
		}
		serveHTTP(c, w, req)
		return w
	}

	listPath := "/api/v1/recordings/" + recID + "/artifacts"
	imgPath := "/api/v1/recordings/" + recID + "/artifacts/2"

	// Full credentials (default empty header or RoleFull) list artifacts and serve image bytes with safe headers.
	w := get(listPath, "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET %s: %d %s", listPath, w.Code, w.Body.String())
	}
	var resp struct {
		Artifacts []recordingwire.Artifact `json:"artifacts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Artifacts) != 2 || resp.Artifacts[0].Title != "Q3 Performance Report" || !resp.Artifacts[1].HasImage {
		t.Fatalf("GET %s payload = %+v", listPath, resp)
	}

	w = get(imgPath, "full")
	if w.Code != http.StatusOK || w.Body.String() != string(imgBytes) ||
		w.Header().Get("Content-Type") != kb.PhotoPNG ||
		w.Header().Get("X-Content-Type-Options") != "nosniff" ||
		w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("GET %s: %d %q headers=%v", imgPath, w.Code, w.Body.String(), w.Header())
	}

	// Non-full scoped credentials are refused on both endpoints.
	for _, p := range []string{listPath, imgPath} {
		if w := get(p, "scoped"); w.Code != http.StatusForbidden {
			t.Errorf("GET %s scoped: %d, want 403", p, w.Code)
		}
	}

	// Non-image doc artifact, unknown numbers, and unknown recording return 404.
	for _, p := range []string{
		"/api/v1/recordings/" + recID + "/artifacts/1",
		"/api/v1/recordings/" + recID + "/artifacts/9",
		"/api/v1/recordings/" + recID + "/artifacts/zero",
		"/api/v1/recordings/" + missingID + "/artifacts",
		"/api/v1/recordings/" + missingID + "/artifacts/1",
	} {
		if w := get(p, ""); w.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d, want 404", p, w.Code)
		}
	}

	// Media markdown used by kb_get includes artifacts.md content.
	md := e.RecordingMediaMarkdown(recID)
	if !strings.Contains(md, "artifacts.md:") || !strings.Contains(md, "[M1]") || !strings.Contains(md, "Q3 Performance Report") {
		t.Fatalf("RecordingMediaMarkdown = %q", md)
	}

	// Deleting the recording returns 410 Gone for both artifact routes.
	delW := httptest.NewRecorder()
	serveHTTP(c, delW, httptest.NewRequest(http.MethodDelete, "/api/v1/kb/recordings/"+recID, nil))
	if delW.Code != http.StatusOK {
		t.Fatalf("DELETE recording: %d %s", delW.Code, delW.Body.String())
	}
	for _, p := range []string{listPath, imgPath} {
		if w := get(p, ""); w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "recording_deleted") {
			t.Errorf("GET %s after delete: %d %s", p, w.Code, w.Body.String())
		}
	}
}
