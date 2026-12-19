package agenthighlightsadapt_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agenthighlights/agenthighlightsadapt"
	"github.com/nwverse/persona/server/internal/assistant/fleetcount/fleetcountadapt"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/proto"
)

// fleetNow is the clock of the busy-owner fleet below.
var fleetNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

// fleetRow is one session of the fleet as the manager lists it, with the owner's engagement and the session's to-do.
type fleetRow struct {
	machine, id, title string
	status, state      string
	pending            int
	updated            time.Time
	opened, userMsg    time.Time
	muted              bool
	todo, direction    string
	urgent, supervised bool
}

// busyOwnerFleet is a hub with seven computers where the assistant runs and supervises most of the work: many of its
// task sessions are working at once, each on an open to-do in a direction, computers restart now and then and leave
// sessions stopped, and the owner starts a few sessions of their own from the phone or the web.
func busyOwnerFleet() ([]proto.Session, []proto.Interaction, []fleetRow) {
	h := func(n float64) time.Time { return fleetNow.Add(-time.Duration(n * float64(time.Hour))) }
	var rows []fleetRow
	// Persona's task sessions working right now, never opened by the owner.
	for i := range 14 {
		rows = append(rows, fleetRow{machine: fmt.Sprintf("computer-%d", 1+i%7), id: fmt.Sprintf("task-work-%02d", i),
			title: fmt.Sprintf("Task %02d", i), status: proto.StatusWorking, state: proto.StateWorking, updated: h(float64(i) / 10),
			todo: fmt.Sprintf("To-do %02d", i), direction: "Reliability", urgent: i%5 == 0, supervised: true})
	}
	rows = append(rows,
		// Persona's task sessions whose turn finished and nobody has read yet.
		fleetRow{machine: "computer-2", id: "task-unread-1", title: "Review sync retries", status: proto.StatusDone, state: proto.StateUnread,
			updated: h(0.5), todo: "Sync retries", direction: "Reliability", supervised: true},
		fleetRow{machine: "computer-3", id: "task-unread-2", title: "Bump test timeouts", status: proto.StatusDone, state: proto.StateUnread,
			updated: h(1.5), todo: "Test timeouts", direction: "Reliability", supervised: true},
		// A computer restarted three hours ago and cut off one of Persona's tasks: its supervisor resumes or reports it.
		fleetRow{machine: "computer-4", id: "task-restart-3h", title: "Migrate settings", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(3), todo: "Settings migration", direction: "Reliability", supervised: true},
		// Older restarts: Persona's task and the owner's own sessions, stopped for days and never looked at again.
		fleetRow{machine: "computer-5", id: "task-restart-5d", title: "Old cleanup", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(5 * 24), todo: "Cleanup", direction: "Reliability", supervised: true},
		fleetRow{machine: "computer-6", id: "own-restart-4d", title: "Try the new parser", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(4 * 24), opened: h(5 * 24), userMsg: h(5 * 24)},
		fleetRow{machine: "computer-7", id: "own-restart-9d", title: "Scratch experiment", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(9 * 24)},
		fleetRow{machine: "computer-1", id: "own-restart-muted", title: "Muted notes", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(3 * 24), muted: true},
		// The owner's own session a restart cut off two days ago, which they had started half a day before that.
		fleetRow{machine: "computer-2", id: "own-restart-2d", title: "Plan the trip budget", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(48), opened: h(60), userMsg: h(60)},
		// The owner's own session a restart cut off an hour ago, right after they wrote to it: that one needs them.
		fleetRow{machine: "computer-3", id: "own-restart-1h", title: "Draft the release notes", status: proto.StatusInterrupted, state: proto.StateUnknown,
			updated: h(1), opened: h(1.5), userMsg: h(1.5)},
		// Sessions the owner started (their first message then) and has not opened since; each finished and was read.
		fleetRow{machine: "computer-4", id: "own-started-1d", title: "Compare phone plans", status: proto.StatusIdle, state: proto.StateIdle,
			updated: h(25), opened: h(26), userMsg: h(26)},
		fleetRow{machine: "computer-5", id: "own-started-2d", title: "Fix the photo export", status: proto.StatusIdle, state: proto.StateIdle,
			updated: h(49), opened: h(50), userMsg: h(50)},
		// One the owner started with its first message in the start itself (a Codex start from the phone): the hub
		// counts that message as the owner's (hub/http.go), and the app opened the new session.
		fleetRow{machine: "computer-6", id: "own-inline-1d", title: "Summarize the logs", status: proto.StatusIdle, state: proto.StateIdle,
			updated: h(29), opened: h(30), userMsg: h(30)},
		// The owner's own session working right now.
		fleetRow{machine: "computer-1", id: "own-working", title: "Rename the albums", status: proto.StatusWorking, state: proto.StateWorking,
			updated: h(0.1), opened: h(0.7), userMsg: h(0.7)},
		// Two sessions waiting on the owner's answer: one of theirs and one of Persona's tasks.
		fleetRow{machine: "computer-7", id: "own-question", title: "Pick a color scheme", status: proto.StatusBlocked, state: proto.StateNeedsYou,
			pending: 1, updated: h(0.3), opened: h(2), userMsg: h(2)},
		fleetRow{machine: "computer-2", id: "task-permission", title: "Deploy preview", status: proto.StatusBlocked, state: proto.StateNeedsYou,
			pending: 1, updated: h(0.2), todo: "Preview deploys", direction: "Reliability", supervised: true},
	)
	sessions := make([]proto.Session, len(rows))
	var cards []proto.Interaction
	for i, r := range rows {
		sessions[i] = proto.Session{MachineID: r.machine, SessionID: r.id, Title: r.title, Cwd: "/home/me/projects/" + r.id,
			Status: r.status, State: r.state, PendingInteractions: r.pending, UpdatedAt: r.updated, StartedByPersona: true}
		if r.pending > 0 {
			cards = append(cards, proto.Interaction{ID: "card-" + r.id, MachineID: r.machine, SessionID: r.id, Kind: "question",
				CreatedAt: r.updated})
		}
	}
	return sessions, cards, rows
}

// busyOwnerRecords attaches each session's view as the manager does (fleetcountadapt) and pairs it with the owner's
// engagement and the session's to-do, as the Highlights handler does.
func busyOwnerRecords() []agenthighlightsadapt.Record {
	sessions, cards, rows := busyOwnerFleet()
	var views fleetcountadapt.Views
	muted := map[string]bool{}
	for _, r := range rows {
		muted[r.id] = r.muted
	}
	views.Attach(sessions, func(s *proto.Session) bool { return muted[s.SessionID] }, cards)
	records := make([]agenthighlightsadapt.Record, len(rows))
	for i, r := range rows {
		records[i] = agenthighlightsadapt.Record{Session: sessions[i], LastOpenedAt: r.opened, LastUserMsgAt: r.userMsg,
			Muted: r.muted, TodoOpen: r.todo != "", TodoUrgent: r.urgent, TodoTitle: r.todo,
			DirectionMember: r.direction != "", DirectionTitle: r.direction, Supervised: r.supervised}
	}
	return records
}

func TestBusyOwnerFleetRanking(t *testing.T) {
	records := busyOwnerRecords()
	// What a restart leaves behind is the error phase in every client's view; Highlights decides how long it waits.
	for _, rec := range records {
		if rec.Session.Status == proto.StatusInterrupted {
			if v := rec.Session.View(); v == nil || v.Phase != "error" || v.Reason == nil || v.Reason.Kind != "restart_interrupted" {
				t.Fatalf("%s: want an error-phase restart_interrupted view, got %+v", rec.Session.SessionID, v)
			}
		}
	}
	got := agenthighlightsadapt.Project(records, clocktest.Fixed(fleetNow).Now())
	var lines []string
	for _, g := range got.Groups {
		lines = append(lines, string(g.Kind))
		for _, it := range g.Items {
			lines = append(lines, fmt.Sprintf("  %s %s %.1f", it.SessionID, it.ReasonCode, it.Score))
		}
	}
	want := []string{
		"needs_you",
		"  task-permission needs_you 990.0",
		"  own-question needs_you 990.0",
		"  own-restart-1h needs_you 950.0",
		"focused",
		"  own-working recent_open 79.1",
		"  own-started-1d recent_open 15.7",
		"  own-inline-1d recent_msg 13.0",
		"  own-started-2d recent_msg 5.5",
		"  own-restart-2d recent_msg -16.2",
		"  task-unread-1 unread 39.0",
		"  task-unread-2 unread 39.0",
		"  task-work-00 working 35.0",
		"  task-work-05 working 35.0",
		"  task-work-10 working 35.0",
		"  task-work-01 working 31.0",
		"  task-work-02 working 31.0",
		"  task-work-03 working 31.0",
		"  task-work-04 working 31.0",
		"  task-work-06 working 31.0",
		"  task-work-07 working 31.0",
		"  task-work-08 working 31.0",
		"  task-work-09 working 31.0",
		"  task-work-11 working 31.0",
		"  task-work-12 working 31.0",
		"  task-work-13 working 31.0",
		"recent_quiet",
		"  own-restart-4d recent_open 0.0",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("busy owner fleet:\ngot:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}
