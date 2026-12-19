package assistant

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Exercise stop settlement's missed-start repair, not just the parking helper.
// A scoped CLI report need not appear as an MCP report tool in the transcript.
func TestReportedWaitSurvivesMissedStartSettlement(t *testing.T) {
	for _, prior := range []string{"none", "pending review", "older park"} {
		for _, parkFirst := range []bool{false, true} {
			if prior != "none" && parkFirst {
				continue
			}
			t.Run(fmt.Sprintf("prior=%s/park_before_repair=%t", prior, parkFirst), func(t *testing.T) {
				s, f, task := newSupervisedServiceOn(t, repositorystore.New(todoTestDB(t)))
				s.stopSuperviseTimers() // Keep immediate signals pending for the watch assertions.
				ctx := t.Context()
				agent := task.Agents[0]
				start := time.Now().Add(-time.Minute).UTC()
				if prior != "none" {
					if _, _, err := s.updateSupervision(ctx, task.ID, func(v *Supervision) bool {
						v.State = reviewPending
						if prior == "older park" {
							v.State = reviewParked
							v.Reviews = append(v.Reviews, TaskReview{At: start.Add(-time.Minute), Verdict: reviewParked,
								Reason: "Previous round's wait", WaitingOn: parkDate, Until: start.Add(time.Hour)})
						}
						return true
					}); err != nil {
						t.Fatal(err)
					}
				}
				deadline := time.Now().Add(5 * time.Minute).UTC().Truncate(time.Second)
				reason := "等到 " + deadline.Format(time.RFC3339) + " 后由主管读回完整 1 小时窗口。" // i18n-ignore: reproduces the live acceptance report.
				raw, _ := json.Marshal(map[string]any{"kind": "blocked", "text": reason})
				c := turnRow(proto.StatusWorking, 2, "")
				f.setSessions(agent.MachineID, c)
				if r := s.agentTool(ctx, agent.MachineID, agent.SessionID, "report_to_supervisor", raw); r.IsError {
					t.Fatalf("report: %+v", r)
				}
				reported := todoNow(s, task.ID)
				if reported.WaitState == nil || reported.Phase != assistantwire.TaskPhaseWaiting {
					t.Fatalf("report not recorded: %+v", reported.WaitState)
				}
				reply := "### Persona 工作报告\n\n- Status: blocked\n- Merged: n/a\n- Deployed: n/a\n- Unblock: other\n- Waiting: " + reason + "\n\n---" // i18n-ignore: literal Agent closeout.
				items := turnPage("reported-wait", reply, true)
				items[0].TS = start
				// The real scoped CLI is a shell tool; do not require an MCP report transcript item.
				items = slices.Insert(items, 1, proto.Item{Kind: proto.KindToolUse, Role: "assistant", ToolName: "exec_command", ToolUseID: "cli-report", ToolInput: json.RawMessage(`{"cmd":"personad tool report_to_supervisor <report>"}`), TS: reported.runtimeAt}, proto.Item{Kind: proto.KindToolResult, ToolUseID: "cli-report", Text: "Sent to your supervisor", TS: reported.runtimeAt})
				f.setItems(items...)
				c = turnRow(proto.StatusDone, 4, reply)
				f.setSessions(agent.MachineID, c)
				s.tasks.mu.Lock()
				delete(s.tasks.working, task.ID) // The start hook was lost, as in the real receipt.
				delete(s.tasks.receipted, task.ID)
				s.tasks.mu.Unlock()
				if parkFirst && prior == "none" {
					cur, _ := s.backfillCloseout(ctx, todoNow(s, task.ID), machineSessions{agent.MachineID: {list: []proto.Session{c}}}, time.Now())
					if cur.Supervision.parking() == nil {
						t.Fatal("fixture did not reproduce the pre-repair park")
					}
				}
				if got := s.settleTurn(ctx, agent.MachineID, agent.SessionID, task.ID); got != settleTaken {
					t.Fatalf("settlement=%v", got)
				}
				cur := todoNow(s, task.ID)
				if cur.Phase != assistantwire.TaskPhaseWaiting || cur.WaitState == nil || !cur.WaitState.Until.Equal(deadline) {
					t.Fatalf("missed-start repair erased the current turn's wait: phase=%s wait=%+v", cur.Phase, cur.WaitState)
				}
				waitFor(t, "the stopped turn's wait judgment", func() bool { return todoNow(s, task.ID).Check != nil })
				s.superviseWatch(ctx, time.Now())
				cur = todoNow(s, task.ID)
				if p := cur.Supervision.parking(); p == nil || !p.Until.Equal(deadline) {
					t.Fatalf("settled wait did not stay parked: %+v", cur.Supervision)
				}
				args, _ := json.Marshal(map[string]any{"id": task.ID})
				readback, err := s.toolTodoGet(ctx, "", task.Supervision.Supervisor, args)
				if err != nil {
					t.Fatal(err)
				}
				for _, field := range []string{"phase: waiting", "wait_state: ", "supervision.state: parked", "supervision.parked: ", `"until":"` + deadline.Format(time.RFC3339) + `"`} {
					if !strings.Contains(readback, field) {
						t.Fatalf("todo_get omitted %q: %s", field, readback)
					}
				}
				if got := pendingKinds(s, task.ID); slices.Contains(got, sigReview) || slices.Contains(got, sigCardlessWait) {
					t.Fatalf("a reported wait became review/owner action: %v", got)
				}
				s.superviseWatch(ctx, deadline)
				if got := pendingKinds(s, task.ID); !slices.Contains(got, sigParkedDue) || slices.Contains(got, sigCardlessWait) {
					t.Fatalf("deadline signals=%v", got)
				}
			})
		}
	}
}

func TestReportedWaitRecoveryRequiresCurrentTurnEvidence(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	reason := "Wait until the observation window closes"
	task := Todo{Phase: assistantwire.TaskPhaseWaiting, runtimeAt: now,
		WaitState: &assistantwire.TaskWaitState{WaitingOn: assistantwire.WaitDate, Reason: reason}}
	reply := automaticCloseout(reason, "", nil)
	for _, tc := range []struct {
		name  string
		items []proto.Item
		want  bool
	}{
		{"report after current prompt", []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Do the task", TS: now.Add(-time.Minute)}}, true},
		{"previous round declaration", []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Do more work", TS: now.Add(time.Minute)}}, false},
		{"latest prompt wins", []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Old round", TS: now.Add(-time.Minute)}, {Role: "user", Kind: proto.KindText, Text: "New round", TS: now.Add(time.Minute)}}, false},
		{"older transcript reaffirms wait", []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Do the task"}, {Role: "assistant", Kind: proto.KindText, Text: reply}}, true},
		{"no timestamp or current declaration", []proto.Item{{Role: "user", Kind: proto.KindText, Text: "Do more work"}, {Role: "assistant", Kind: proto.KindText, Text: "Working on the next step"}}, false},
		{"different declaration", []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: automaticCloseout("A different dependency", "", nil)}}, false},
		{"truncated declaration", []proto.Item{{Role: "assistant", Kind: proto.KindText, Text: reply, FullSize: len(reply) + 10}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := task.waitReportedInTurn(tc.items); got != tc.want {
				t.Fatalf("preserve wait=%t want=%t", got, tc.want)
			}
		})
	}
	task.Phase = assistantwire.TaskPhaseWorking
	if task.waitReportedInTurn([]proto.Item{{Role: "assistant", Kind: proto.KindText, Text: reply}}) {
		t.Fatal("a non-waiting task was treated as a declared wait")
	}
}
