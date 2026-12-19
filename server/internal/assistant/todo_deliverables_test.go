//go:build !assistant_shard || assistant_todo

package assistant

import (
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTaskDeliverablesPreferCurrentCriterionAndLatestChecks(t *testing.T) {
	a := assistantwire.CriterionArtifact{Kind: assistantwire.CriterionArtifactKindFile, MachineID: "box", Path: "/tmp/report.html"}
	image := assistantwire.CriterionArtifact{Kind: assistantwire.CriterionArtifactKindImage, MachineID: "box", Path: "/tmp/preview.png"}
	old := assistantwire.CriterionArtifact{Kind: assistantwire.CriterionArtifactKindURL, URL: "https://example.com/obsolete"}
	task := Todo{Supervision: &Supervision{Criteria: []db.TodoCriterion{{Criterion: "Report", Artifacts: []assistantwire.CriterionArtifact{a}}}, Reviews: []TaskReview{{Checks: []ReviewCheck{{Artifacts: []assistantwire.CriterionArtifact{old}}}}, {Checks: []ReviewCheck{{Artifacts: []assistantwire.CriterionArtifact{a, image}}}}}}}
	got := registeredDeliverables(task)
	if len(got) != 2 || got[0].Path != a.Path || got[1].Path != image.Path {
		t.Fatalf("products = %+v", got)
	}
}

func TestTaskDeliverablesFinalReplyIsBoundAndEnded(t *testing.T) {
	for _, mode := range []string{"final", "partial", "peer", "old", "running", "dismissed"} {
		t.Run(mode, func(t *testing.T) {
			s, f, task := newSupervisedService(t)
			now := time.Now().UTC()
			at := now.Add(-time.Second)
			task.CreatedAt = now.Add(-time.Hour)
			task.ReopenedAt = nil
			task.Agents = []TodoAgent{{MachineID: "box", SessionID: "agent", LinkedAt: at.Add(-time.Second)}}
			if mode == "dismissed" {
				task.Agents[0].DismissedAt = &at
			}
			if mode == "old" {
				at = task.CreatedAt.Add(-time.Second)
			}
			prompt := proto.Item{Role: "user", Kind: proto.KindText, Text: "Prepare the report", TS: at}
			if mode == "peer" {
				prompt.From = "another-session"
			}
			items := []proto.Item{prompt, {Role: "assistant", Kind: proto.KindText, Text: "file: /tmp/report.html\nfile: /tmp/preview.png\nhttps://example.com/report", TS: at}}
			if mode != "running" {
				items = append(items, proto.Item{ID: "end", Kind: "turn_duration", TS: at})
			}
			if mode == "partial" {
				task.Supervision.Criteria = []db.TodoCriterion{{Criterion: "Report", Artifacts: []assistantwire.CriterionArtifact{{Kind: assistantwire.CriterionArtifactKindPr, URL: "https://github.com/example/demo/pull/1"}}}}
			}
			f.setItems(items...)
			got := s.taskDeliverables(t.Context(), task, now)
			if mode == "final" || mode == "partial" {
				if len(got.Sources) != 1 || got.Sources[0].MachineID != "box" || got.Sources[0].SessionID != "agent" || !strings.Contains(got.Sources[0].Text, "/tmp/report.html") {
					t.Fatalf("missing bound final: %+v", got)
				}
			} else if len(got.Sources) != 0 {
				t.Fatalf("leaked %s final: %+v", mode, got)
			}
		})
	}
}

func TestTaskDeliverablesUserCheckUsesOnlyTheReviewedRound(t *testing.T) {
	for _, mode := range []string{"reviewed-round", "later-session-turn", "later-done-report"} {
		t.Run(mode, func(t *testing.T) {
			s, f, task := newSupervisedService(t)
			now := time.Now().UTC()
			at := now.Add(-time.Minute)
			reviewAt := at.Add(time.Second)
			task.CreatedAt = now.Add(-2 * time.Hour)
			task.Agents = []TodoAgent{{MachineID: "box", SessionID: "reused", LinkedAt: at.Add(-time.Minute)}}
			task.Supervision.State = reviewUserCheck
			task.Supervision.Reviews = []TaskReview{{At: reviewAt, Verdict: reviewAccepted, UserCheck: true}}
			text := "Artifact: file /tmp/translation.png"
			if mode != "reviewed-round" {
				reviewAt = at.Add(-time.Second)
				task.Supervision.Reviews[0].At = reviewAt
				text = "Artifact: file /tmp/main-content-refresh-evidence.zip"
			}
			if mode == "later-done-report" {
				task.Supervision.Progress = &TaskProgress{Kind: "done", Text: text, At: at}
			} else {
				f.setItems(
					proto.Item{Role: "user", Kind: proto.KindText, Text: "Continue the other deployment batch", TS: at},
					proto.Item{Role: "assistant", Kind: proto.KindText, Text: text, TS: at},
					proto.Item{ID: "end", Kind: "turn_duration", TS: at},
				)
			}
			got := s.taskDeliverables(t.Context(), task, now)
			if mode == "reviewed-round" {
				if len(got.Sources) != 1 || !strings.Contains(got.Sources[0].Text, "/tmp/translation.png") {
					t.Fatalf("reviewed round lost: %+v", got)
				}
			} else if len(got.Sources) != 0 {
				t.Fatalf("later unrelated work leaked into acceptance products: %+v", got.Sources)
			}
		})
	}
}

func TestTaskDeliverablesRouteRejectsNonOwnerAndMissingTask(t *testing.T) {
	s, _, task := newSupervisedService(t)
	for _, role := range []string{"extension", "readonly"} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/todos/"+task.ID+"/deliverables", nil)
		req.Header.Set(RoleHeader, role)
		out := httptest.NewRecorder()
		s.ServeHTTP(out, req)
		if out.Code != http.StatusForbidden {
			t.Fatalf("%s read final words: %d %s", role, out.Code, out.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/todos/"+task.ID+"/deliverables", nil)
	out := httptest.NewRecorder()
	s.ServeHTTP(out, req)
	if out.Code != http.StatusOK || !strings.Contains(out.Body.String(), "artifacts") {
		t.Fatalf("owner route: %d %s", out.Code, out.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/todos/missing/deliverables", nil)
	out = httptest.NewRecorder()
	s.ServeHTTP(out, req)
	if out.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", out.Code)
	}
}

func TestTaskDeliverablesOfflineReportKeepsItsBinding(t *testing.T) {
	s, _, task := newSupervisedService(t)
	now := time.Now().UTC()
	at := now.Add(-time.Second)
	released := now
	task.CreatedAt = now.Add(-time.Hour)
	task.Agents = []TodoAgent{{MachineID: "box", SessionID: "reporter", LinkedAt: at.Add(-time.Second), ReleasedAt: &released}}
	task.Supervision.Progress = &TaskProgress{Kind: "done", Text: "file: /tmp/report.html", At: at}
	got := s.taskDeliverables(t.Context(), task, now)
	if len(got.Sources) != 1 || got.Sources[0].SessionID != "reporter" {
		t.Fatalf("lost offline report: %+v", got)
	}
	task.ReopenedAt = &now
	if got := s.taskDeliverables(t.Context(), task, now); len(got.Sources) != 0 {
		t.Fatal("old report crossed reopen")
	}
}
