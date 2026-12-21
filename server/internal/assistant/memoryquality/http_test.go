package memoryquality

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
	"github.com/nwverse/persona/server/internal/assistant/memorylab"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

var qualityHTTPSequence atomic.Int64

func useQualityControls(t *testing.T, settings *assistantwire.MemoryQualitySettings) {
	t.Helper()
	store := platformtest.NewBase(t).MemStore()
	if settings != nil {
		if err := store.PutSetting(t.Context(), memorycontrols.SettingsKey, *settings); err != nil {
			t.Fatal(err)
		}
	}
	if err := memorycontrols.Load(t.Context(), store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = memorycontrols.Load(t.Context(), nil) })
}

func getQualityReport(t *testing.T, mux http.Handler, readOnly bool) (int, assistantwire.MemoryQualityReportResponse, string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/assistant/memory/quality-report", nil)
	if readOnly {
		req.Header.Set(assistantwire.RoleHeader, "answer_only")
	}
	mux.ServeHTTP(recorder, req)
	var response assistantwire.MemoryQualityReportResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode report: %v; body=%s", err, recorder.Body.String())
	}
	return recorder.Code, response, recorder.Body.String()
}

func TestQualityReportHTTPUsesLiveReplayAndHidesItWhenOff(t *testing.T) {
	mux := http.NewServeMux()
	Serve(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) })
	useQualityControls(t, nil)
	code, response, body := getQualityReport(t, mux, false)
	if code != http.StatusOK || response.Enabled || response.Report != nil || body != "{\"enabled\":false}\n" {
		t.Fatalf("default report status=%d response=%+v body=%q", code, response, body)
	}

	useQualityControls(t, &assistantwire.MemoryQualitySettings{QualityReport: true, TaskOutcomeEvidence: true})
	_, before, _ := getQualityReport(t, mux, false)
	if before.Report == nil || !before.Enabled {
		t.Fatalf("enabled report is absent: %+v", before)
	}
	sequence := qualityHTTPSequence.Add(1)
	taskID := fmt.Sprintf("quality-http-task-%d", sequence)
	entryID := fmt.Sprintf("quality-http-entry-%d", sequence)
	const memoryText = "private-memory-body-do-not-expose"
	at := time.Date(2026, 12, 16, 1, 2, 3, 0, time.UTC)
	entries := []proto.AssistantEntry{{ID: proto.AssistantEntryID(entryID), Text: memoryText}}
	if delivered := memorylab.RecordTaskInjections(nil, taskID, "main", entries, at); len(delivered) != 1 {
		t.Fatalf("delivered=%d, want 1", len(delivered))
	}
	memorylab.RecordTaskOutcome(nil, taskID, at.Add(time.Minute), nil)
	code, after, body := getQualityReport(t, mux, false)
	if code != http.StatusOK || after.Report == nil {
		t.Fatalf("report status=%d response=%+v", code, after)
	}
	if after.Report.TotalInjections != before.Report.TotalInjections+1 ||
		after.Report.UnlabeledInjections != before.Report.UnlabeledInjections+1 ||
		after.Report.OutcomeTasks != before.Report.OutcomeTasks+1 ||
		after.Report.OutcomeSuccessful != before.Report.OutcomeSuccessful+1 ||
		after.Report.TotalInjectionBytes != before.Report.TotalInjectionBytes+int64(len(memoryText)) {
		t.Fatalf("report did not include the new observation: before=%+v after=%+v", before.Report, after.Report)
	}
	for _, private := range []string{memoryText, taskID, entryID} {
		if strings.Contains(body, private) {
			t.Fatalf("report exposed %q: %s", private, body)
		}
	}

	useQualityControls(t, &assistantwire.MemoryQualitySettings{TaskOutcomeEvidence: true})
	code, response, _ = getQualityReport(t, mux, false)
	if code != http.StatusOK || response.Enabled || response.Report != nil {
		t.Fatalf("disabled report status=%d response=%+v", code, response)
	}
	code, _, _ = getQualityReport(t, mux, true)
	if code != http.StatusForbidden {
		t.Fatalf("read-only role status=%d, want 403", code)
	}
}
