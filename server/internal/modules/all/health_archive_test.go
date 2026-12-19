//go:build !persona_without_health && !persona_core_only

package all

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Archive limits in the phone upload protocol.
const (
	archiveMaxDecoded = 24 << 20
	archiveMaxGzip    = 4 << 20
)

func archiveHarness(t *testing.T) *healthService {
	t.Helper()
	return serveHealth(t, newHealthHost(t, healthDB(t)))
}

func archiveTestBatch(id string, n, from int, mut ...func(map[string]any)) string {
	var samples []map[string]any
	for i := from; i < from+n; i++ {
		at := time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Minute).Format(time.RFC3339)
		samples = append(samples, map[string]any{"uuid": fmt.Sprintf("3C1E0000-0000-4000-8000-%012d", i), "start": at, "end": at,
			"value": 0.97, "unit": "%", "source": 0, "device": 0, "metadata": map[string]any{"HKWasUserEntered": true}})
	}
	b := map[string]any{"v": 1, "batch_id": id,
		"stream":  map[string]any{"install_id": "install-1", "time_zone": "Europe/Berlin", "device_model": "iPhone00,0", "os_version": "0.0", "app_version": "1.0"},
		"trigger": "foreground", "type": "oxygen_saturation", "kind": "quantity", "generation": 0, "phase": "backfill", "complete": false,
		"anchor": "a1.x", "sources": []any{map[string]any{"bundle_id": "com.apple.health.x", "name": "Apple Watch", "version": "0.0"}},
		"devices": []any{map[string]any{"name": "Apple Watch", "model": "Watch", "hardware": "Watch0,0", "product_type": "Watch0,0"}},
		"samples": samples}
	for _, m := range mut {
		m(b)
	}
	out, _ := json.Marshal(b)
	return string(out)
}

func archiveOn(t *testing.T, s *healthService) {
	t.Helper()
	if w := intakeHTTP(s, "PUT", "/api/v1/assistant/health/archive/settings", `{"enabled":true,"revision":0}`, "full"); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"enabled":true,"revision":1`) {
		t.Fatalf("switch on: %d %s", w.Code, w.Body)
	}
}

func TestHealthArchiveSwitchIsOffByDefaultAndRevisioned(t *testing.T) {
	s := archiveHarness(t)
	if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/settings", "", "scoped"); w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"enabled":false,"revision":0}` {
		t.Fatalf("default: %d %s", w.Code, w.Body)
	}
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", archiveTestBatch("b1", 1, 0), "full"); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), "health_archive_disabled") {
		t.Fatalf("upload while off: %d %s", w.Code, w.Body)
	}
	if w := intakeHTTP(s, "PUT", "/api/v1/assistant/health/archive/settings", `{"enabled":true,"revision":0}`, "scoped"); w.Code != http.StatusForbidden {
		t.Fatalf("a scoped credential switched it: %d", w.Code)
	}
	archiveOn(t, s)
	if w := intakeHTTP(s, "PUT", "/api/v1/assistant/health/archive/settings", `{"enabled":false,"revision":0}`, "full"); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), `"settings":{"enabled":true,"revision":1}`) {
		t.Fatalf("stale revision: %d %s", w.Code, w.Body)
	}
}

func TestHealthArchiveUploadAndRead(t *testing.T) {
	s := archiveHarness(t)
	archiveOn(t, s)
	// gzip, as the phone sends it
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	_, _ = zw.Write([]byte(archiveTestBatch("b1", 3, 0)))
	_ = zw.Close()
	r := httptest.NewRequest("POST", "/api/v1/assistant/health/archive/batches", &z)
	r.Header.Set(assistantwire.RoleHeader, "full")
	r.Header.Set("Content-Encoding", "gzip")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var res assistantwire.HealthArchiveBatchResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || res.Inserted != 3 || res.Duplicate {
		t.Fatalf("gzip upload: %d %s", w.Code, w.Body)
	}
	// The same batch again: its first answer.
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", archiveTestBatch("b1", 3, 0), "full"); w.Code != 200 || !strings.Contains(w.Body.String(), `"duplicate":true`) {
		t.Fatalf("retry: %d %s", w.Code, w.Body)
	}
	for _, role := range []string{"scoped", "extension", "readonly", "answer"} {
		if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", archiveTestBatch("b2", 1, 9), role); w.Code != http.StatusForbidden {
			t.Fatalf("upload by %s: %d", role, w.Code)
		}
	}
	for _, role := range []string{"readonly", "answer"} {
		if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/changes", "", role); w.Code != http.StatusForbidden {
			t.Fatalf("read by %s: %d", role, w.Code)
		}
	}
	w = intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/changes?after=0&limit=2", "", "scoped")
	var page assistantwire.HealthArchiveChanges
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Changes) != 2 || !page.HasMore {
		t.Fatalf("changes: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{`"uuid":"3C1E0000-0000-4000-8000-000000000000"`, `"type":"oxygen_saturation"`, `"start":"2026-11-27T00:00:00.000Z"`,
		`"tz":"Europe/Berlin"`, `"tz_source":"stream"`, `"value":0.97`, `"unit":"%"`, `"source_bundle_id":"com.apple.health.x"`,
		`"source_name":"Apple Watch"`, `"source_version":"0.0"`, `"device":{"name":"Apple Watch","model":"Watch","hardware":"Watch0,0","product_type":"Watch0,0"}`,
		`"metadata":{"HKWasUserEntered":true}`, `"op":"upsert"`} {
		if !strings.Contains(body, want) {
			t.Errorf("changes lack %s: %s", want, body)
		}
	}
	w = intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/changes?after="+page.Next, "", "extension")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"has_more":false`) || strings.Count(w.Body.String(), `"uuid"`) != 1 {
		t.Fatalf("next page: %d %s", w.Code, w.Body)
	}
	w = intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/samples?type=oxygen_saturation&start=2026-11-27T00:01:00Z&end=2026-11-28T00:00:00Z", "", "scoped")
	var samples assistantwire.HealthArchiveSamplePage
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &samples) != nil || len(samples.Samples) != 2 || samples.HighWater == "0" {
		t.Fatalf("samples: %d %s", w.Code, w.Body)
	}
	if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/batches/b1", "", "scoped"); w.Code != 200 || !strings.Contains(w.Body.String(), `"inserted":3`) {
		t.Fatalf("batch status: %d %s", w.Code, w.Body)
	}
	if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/batches/nope", "", "full"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown batch: %d", w.Code)
	}
	w = intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/status", "", "scoped")
	var st assistantwire.HealthArchiveStatus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &st) != nil || !st.Enabled || st.Live != 3 || len(st.Streams) != 1 ||
		st.Streams[0].Types[0].Anchor != "a1.x" || st.Streams[0].Types[0].Phase != assistantwire.HealthArchiveBackfill {
		t.Fatalf("status: %d %s", w.Code, w.Body)
	}
}

func TestHealthArchiveRefusesMalformedBatchesButNoTypes(t *testing.T) {
	s := archiveHarness(t)
	archiveOn(t, s)
	bad := []func(map[string]any){
		func(b map[string]any) { b["v"] = 2 },
		func(b map[string]any) { b["batch_id"] = "bad id" },
		func(b map[string]any) { b["type"] = "not a name" },
		func(b map[string]any) { b["trigger"] = "whenever" },
		func(b map[string]any) { b["phase"] = "done" },
		func(b map[string]any) { b["samples"].([]map[string]any)[0]["uuid"] = "x" },
		func(b map[string]any) { b["samples"].([]map[string]any)[0]["source"] = 5 },
		func(b map[string]any) { b["samples"].([]map[string]any)[0]["end"] = "2026-11-26T00:00:00Z" },
		func(b map[string]any) { b["samples"].([]map[string]any)[0]["start"] = "2999-01-01T00:00:00Z" },
		func(b map[string]any) { b["samples"].([]map[string]any)[0]["metadata"] = []any{1} },
		func(b map[string]any) { b["deleted"] = []string{"nope"} },
	}
	for i, m := range bad {
		if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", archiveTestBatch(fmt.Sprintf("bad%d", i), 1, 0, m), "full"); w.Code != http.StatusBadRequest {
			t.Errorf("malformed batch %d: %d %s", i, w.Code, w.Body)
		}
	}
	// A type and a class this hub has never heard of are kept: there is no allow-list.
	ecg := archiveTestBatch("ecg", 1, 50, func(b map[string]any) {
		b["type"], b["kind"] = "electrocardiogram", "electrocardiogram"
		sm := b["samples"].([]map[string]any)[0]
		sm["value"], sm["unit"] = nil, ""
		sm["extra"] = map[string]any{"classification": "sinusRhythm", "voltage": []float64{0.1, 0.2}}
	})
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", ecg, "full"); w.Code != 200 {
		t.Fatalf("ECG: %d %s", w.Code, w.Body)
	}
	newer := archiveTestBatch("newer", 1, 60, func(b map[string]any) { b["type"], b["kind"] = "a_future_type", "a_future_class" })
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", newer, "full"); w.Code != 200 {
		t.Fatalf("future type: %d %s", w.Code, w.Body)
	}
	w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/changes?types=electrocardiogram", "", "full")
	if !strings.Contains(w.Body.String(), `"extra":{"classification":"sinusRhythm","voltage":[0.1,0.2]}`) || !strings.Contains(w.Body.String(), `"value":null`) {
		t.Fatalf("ECG kept: %s", w.Body)
	}
	for _, q := range []string{"?after=-1", "?limit=0", "?limit=2001", "?types=a,b%20c"} {
		if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/changes"+q, "", "full"); w.Code != http.StatusBadRequest {
			t.Errorf("changes%s: %d", q, w.Code)
		}
	}
	for _, q := range []string{"", "?type=x&start=yesterday", "?type=x&cursor=%21", "?type=x&start=2026-11-28T00:00:00Z&end=2026-11-27T00:00:00Z", "?type=x&include_deleted=maybe"} {
		if w := intakeHTTP(s, "GET", "/api/v1/assistant/health/archive/samples"+q, "", "full"); w.Code != http.StatusBadRequest {
			t.Errorf("samples%s: %d", q, w.Code)
		}
	}
	big := strings.Repeat("x", archiveMaxDecoded+1)
	if w := intakeHTTP(s, "POST", "/api/v1/assistant/health/archive/batches", big, "full"); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized: %d", w.Code)
	}
	r := httptest.NewRequest("POST", "/api/v1/assistant/health/archive/batches", strings.NewReader("{}"))
	r.Header.Set(assistantwire.RoleHeader, "full")
	r.Header.Set("Content-Encoding", "br")
	rw := httptest.NewRecorder()
	s.ServeHTTP(rw, r)
	if rw.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("unknown encoding: %d", rw.Code)
	}
}

// TestHealthArchiveGzipBombIsRefused: a small gzip body that inflates past the decoded limit is refused.
func TestHealthArchiveGzipBombIsRefused(t *testing.T) {
	s := archiveHarness(t)
	archiveOn(t, s)
	var z bytes.Buffer
	zw := gzip.NewWriter(&z)
	chunk := bytes.Repeat([]byte(" "), 1<<20)
	for range archiveMaxDecoded>>20 + 1 {
		_, _ = zw.Write(chunk)
	}
	_ = zw.Close()
	if z.Len() > archiveMaxGzip {
		t.Fatalf("test body too big: %d", z.Len())
	}
	r := httptest.NewRequest("POST", "/api/v1/assistant/health/archive/batches", &z)
	r.Header.Set(assistantwire.RoleHeader, "full")
	r.Header.Set("Content-Encoding", "gzip")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("gzip bomb: %d", w.Code)
	}
}
