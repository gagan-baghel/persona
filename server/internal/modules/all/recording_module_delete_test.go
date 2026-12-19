//go:build !persona_without_recording && !persona_core_only

package all

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// A delete can reach the hub before the phone's first upload. Both that delete and
// a repeated one report false, but neither lets a late upload recreate the recording.
func TestRecordingDeleteRouteKeepsTombstones(t *testing.T) {
	m := newRecordingModule(t)
	const path = "/api/v1/recordings/"
	m.upload(moduleMeetingID, 1, nil)
	if out := m.do("DELETE", path+moduleMeetingID, "", nil, http.StatusOK); out["deleted"] != true {
		t.Fatalf("delete stored recording: %v", out)
	}
	if _, ok := m.engine().Store.Recording(moduleMeetingID); ok {
		t.Fatal("delete left the recording in the store")
	}
	for _, id := range []string{moduleMeetingID, moduleOtherID} {
		if out := m.do("DELETE", path+id, "", nil, http.StatusOK); out["deleted"] != false {
			t.Fatalf("delete missing recording %s: %v", id, out)
		}
		upload := map[string]any{"revision": 2, "started_at": time.Now().UTC(), "device": "phone", "kind": "meeting"}
		wantRecordingCode(t, m.do("PUT", path+id, "", upload, http.StatusGone), "recording_deleted")
	}

	m.reopen(true)
	all := m.do("GET", "/api/v1/recordings", "", nil, http.StatusOK)
	deleted, _ := all["deleted"].([]any)
	kept, ok := all["recordings"].([]any)
	if !slices.Equal(deleted, []any{moduleMeetingID, moduleOtherID}) || !ok || len(kept) != 0 {
		t.Fatalf("reconciliation after reopening read-only: %v", all)
	}
}

// Deleting a phone recording through the Knowledge delete path (Engine.DeleteRecording, served by Core
// DELETE /api/v1/kb/recordings/{id}) writes a tombstone so GET /api/v1/recordings tells the phone to drop
// its local copy and any late PUT re-upload is rejected with 410 recording_deleted.
func TestKBRecordingDeleteBlocksPhoneReupload(t *testing.T) {
	m := newRecordingModule(t)
	now := time.Now().UTC()
	m.upload(moduleMeetingID, 1, map[string]any{
		"title":    "Phone roadmap call",
		"device":   "phone",
		"complete": true,
		"ended_at": now.Format(time.RFC3339),
	})

	deleted, err := m.engine().DeleteRecording(moduleMeetingID, now)
	if err != nil || !deleted {
		t.Fatalf("DeleteRecording(%s) = (%v, %v), want (true, nil)", moduleMeetingID, deleted, err)
	}

	all := m.do("GET", "/api/v1/recordings", "", nil, http.StatusOK)
	rawDeleted, _ := all["deleted"].([]any)
	var deletedIDs []string
	for _, item := range rawDeleted {
		if id, ok := item.(string); ok {
			deletedIDs = append(deletedIDs, id)
		}
	}
	if !slices.Contains(deletedIDs, moduleMeetingID) {
		t.Fatalf("GET /api/v1/recordings deleted = %v, want %s", deletedIDs, moduleMeetingID)
	}
	if rawRecs, _ := all["recordings"].([]any); len(rawRecs) != 0 {
		t.Fatalf("GET /api/v1/recordings still lists deleted recording: %v", rawRecs)
	}

	out := m.do("PUT", "/api/v1/recordings/"+moduleMeetingID, "", map[string]any{
		"revision":   2,
		"started_at": now.Add(-15 * time.Minute).Format(time.RFC3339),
		"ended_at":   now.Format(time.RFC3339),
		"duration":   40,
		"language":   "en-US",
		"device":     "phone",
		"complete":   true,
		"kind":       "meeting",
		"segments":   []map[string]any{{"start": 0, "end": 9, "text": "Phone attempting to re-upload"}},
	}, http.StatusGone)
	if out["code"] != "recording_deleted" {
		t.Fatalf("phone re-upload after delete: code = %v, want %q (%v)", out["code"], "recording_deleted", out)
	}
	if _, ok := m.engine().Store.Recording(moduleMeetingID); ok {
		t.Fatal("rejected phone re-upload recreated the deleted recording")
	}
}
