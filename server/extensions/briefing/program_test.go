package briefing

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPrepareBoundedSummary(test *testing.T) {
	facts := snapshot{At: time.Now(), Waiting: 31, Failed: 2, Done: 1, Accept: 30, Later: 4, Topics: 3}
	ordered := []string{"waiting", "failed", "done", "accept", "later", "topics"}
	result := prepare(facts)
	if !slices.Equal(result.Summary, ordered) || result.Quiet || !result.Checkpoint || result.WaitingRows != 30 || result.AcceptRows != 30 {
		test.Fatalf("complete snapshot: %+v", result)
	}
	facts.Truncated = true
	result = prepare(facts)
	if result.Checkpoint || result.Quiet || !slices.Equal(result.Summary, append(ordered, "incomplete")) {
		test.Fatalf("truncated snapshot: %+v", result)
	}
	facts = snapshot{At: facts.At, Report: true}
	if result = prepare(facts); !result.FallbackOnly || result.Quiet || result.Checkpoint {
		test.Fatalf("report: %+v", result)
	}
}

func TestQuietWindow(test *testing.T) {
	now := time.Now()
	boundary := now.Add(-12 * time.Hour)
	facts := snapshot{At: now, DisabledAt: &boundary}
	if prepare(facts).Quiet {
		test.Fatal("missed a disable at the start of the window")
	}
	boundary = boundary.Add(-time.Nanosecond)
	if result := prepare(facts); !result.Quiet || !slices.Equal(result.Summary, []string{"none"}) {
		test.Fatalf("old disable: %+v", result)
	}
	facts.WaitingUnknown = true
	if result := prepare(facts); result.Quiet || !slices.Equal(result.Summary, []string{"waiting_unknown"}) {
		test.Fatalf("unknown waits: %+v", result)
	}
}

func TestPrepareRejectsUnexpectedData(test *testing.T) {
	const valid = `{"At":"2026-12-01T00:00:00Z"}`
	program := Program()
	for _, body := range []string{`{}`, `{`, valid + valid, valid + strings.Repeat(" ", 4096), `{"At":"2026-12-01T00:00:00Z","Title":"private"}`} {
		response := httptest.NewRecorder()
		program.HTTP.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/prepare", strings.NewReader(body)))
		if response.Code != http.StatusBadRequest {
			test.Fatalf("accepted invalid projection (%d bytes): %d", len(body), response.Code)
		}
	}
}
