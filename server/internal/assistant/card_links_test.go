package assistant

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCardLinksReviewPropagation(t *testing.T) {
	for _, verdict := range []string{"accepted", "accepted_conclusion", "needs_user"} {
		for _, legacy := range []bool{false, true} {
			t.Run(verdict+map[bool]string{true: "/legacy", false: "/multiple"}[legacy], func(t *testing.T) {
				s, f, todo, _, _ := conclusionService(t, false)
				waitsForReview(t, s, f, todo.ID, "Ready for review")
				reviewVerdict := verdict
				if verdict == "accepted_conclusion" {
					reviewVerdict = "accepted"
				}
				args := map[string]any{"verdict": reviewVerdict, "note": "Ready", "reason": "Review these changes", "recommend": "Approve", "user_check": verdict == "accepted"}
				want := []visualLink{{Label: "Search change", URL: "https://example.com/search"}, {Label: "API change", URL: "https://example.com/api"}, {Label: "Client patch", URL: "https://example.com/client"}}
				if legacy {
					args["link"] = want[0].URL
					want = nil
				} else {
					args["links"] = want
				}
				reviewTask(t, s, todo.ID, args)
				a := askOf(s, todo.ID)
				if a == nil || !reflect.DeepEqual(a.Links, want) {
					t.Fatalf("stored ask links: %+v; want %+v", a, want)
				}
				if verdict != "accepted_conclusion" {
					listed := listedAsk(t, s, todo.ID)
					data, _ := json.Marshal(listed["links"])
					var got []visualLink
					if err := json.Unmarshal(data, &got); err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("listed links %s, want %+v: %v", data, want, err)
					}
					if listed["link"] != "https://example.com/search" {
						t.Fatalf("old client primary URL lost: %v", listed["link"])
					}
				}
				card := s.conclusionCard(context.Background(), todo, *a).JSON()
				if !a.Conclusion {
					card = s.acceptCard(context.Background(), todo, *a, false).JSON()
				}
				for _, link := range want {
					if !strings.Contains(card, link.URL) || !strings.Contains(card, link.Label) {
						t.Errorf("card missing %+v", link)
					}
				}
				if !strings.Contains(card, "https://example.com/search") {
					t.Fatal("legacy primary link missing from card")
				}
				// Reload the JSON persistence shape, including the durable review used for recovery.
				raw, _ := json.Marshal(a)
				var restored acceptAsk
				_ = json.Unmarshal(raw, &restored)
				if !reflect.DeepEqual(restored.Links, want) {
					t.Fatalf("persistence lost links: %s", raw)
				}
				task := todoNow(s, todo.ID)
				review := task.Supervision.Reviews[len(task.Supervision.Reviews)-1]
				if !reflect.DeepEqual(review.Links, want) {
					t.Fatalf("review recovery lost links: %+v", review.Links)
				}
			})
		}
	}
}

func TestCardLinksEscalatePropagation(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{true: "legacy", false: "multiple"}[legacy], func(t *testing.T) {
			e, ix := unattendedPermissionEnv(t, OriginTask)
			e.raise(ix)
			t.Cleanup(func() { _ = e.s.resolve(ix.ID, proto.Resolution{Dismiss: true}) })
			args := map[string]any{"interaction_id": ix.ID, "reason": "Owner must decide", "recommend": "Allow", "prior_decision": "none", "new_context": "new case"}
			want := []visualLink{{Label: "Search", URL: "https://example.com/search"}, {Label: "API", URL: "https://example.com/api"}}
			if legacy {
				args["link"] = want[0].URL
				want = []visualLink{{Label: "example.com", URL: want[0].URL}}
			} else {
				args["links"] = want
			}
			if _, err := runJSON(t, e.s, "conv1", "ask_escalate", args); err != nil {
				t.Fatal(err)
			}
			shown := e.lastShown(ix.ID)
			if shown.Delegate == nil || !reflect.DeepEqual(shown.Delegate.Links, want) {
				t.Fatalf("owner card lost links: %+v", shown.Delegate)
			}
			raw, _ := json.Marshal(shown)
			var restored proto.Interaction
			_ = json.Unmarshal(raw, &restored)
			if restored.Delegate == nil || !reflect.DeepEqual(restored.Delegate.Links, want) {
				t.Fatalf("wire lost links: %s", raw)
			}
		})
	}
}

func TestCardLinksReuseVisualPolicy(t *testing.T) {
	links := normalizedCardLinks("https://example.com/old", []visualLink{{Label: " Labeled ", URL: "https://example.com/new"}, {Label: "Duplicate", URL: "https://example.com/new"}, {Label: "Bad", URL: "javascript:alert(1)"}})
	if len(links) != 2 || links[0].Label != "Labeled" || links[1].URL != "https://example.com/old" {
		t.Fatalf("unsafe or duplicate links: %+v", links)
	}
	if len(normalizedCardLinks("", nil)) != 0 {
		t.Fatal("empty legacy card gained links")
	}
}

func TestCardLinksTaskEscalation(t *testing.T) {
	e := newRouteEnv(t, nil, true)
	ix := askQuestion("linked-task", "worker-1")
	e.raise(ix)
	e.noticeWith("lead1", "interaction_id="+ix.ID)
	links := []visualLink{{Label: "Search", URL: "https://example.com/search"}, {Label: "API", URL: "https://example.com/api"}}
	if _, err := runJSON(t, e.s, "lead1", "ask_escalate", map[string]any{"prior_decision": "none in fixture", "new_context": "new fixture context", "todo_id": e.todo.ID, "reason": "Owner choice", "recommend": "Allow", "links": links}); err != nil {
		t.Fatal(err)
	}
	shown := e.lastShown(ix.ID)
	if shown.Delegate == nil || !reflect.DeepEqual(shown.Delegate.Links, links) {
		t.Fatalf("task escalation lost links: %+v", shown.Delegate)
	}
}
