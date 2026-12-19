//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// Keep both durable work and interaction history across manager instances.
type scheduledReplyStore struct {
	*fleetMem
	workStore
}

func scheduledReplyFleet(t *testing.T, st Store) (*Service, *fakeHub, *fleetDevs) {
	t.Helper()
	f := readyHub()
	d := newFleetDevs()
	node := d.add("server", "Computer")
	node.call = func(method string, params json.RawMessage) (any, error) {
		return f.DeviceCall(context.Background(), DeviceCall{Device: "server", Method: method, Params: params})
	}
	s := newServiceOnOpts(t, f, st, Options{Devices: d})
	if _, err := s.updateSettings(t.Context(), func(v *Settings) error { v.Main, v.MachineID = "main", "server"; return nil }); err != nil {
		t.Fatal(err)
	}
	return s, f, d
}

func TestProseReplyQuietFreshRunDoesNotBecomeBusy(t *testing.T) {
	s, f, d := scheduledReplyFleet(t, nil)
	x := newQuietFixture(t, s, f, func(task *schedule.Task) { task.FreshEachRun = true })
	machine, _ := s.fleetMachine("server")
	x.done.Cwd = machine.assistantCwd()
	working := x.done
	working.Status = proto.StatusWorking
	d.setSessions("server", []proto.Session{working})
	if err := x.callQuiet(t, "No new action needed."); err != nil {
		t.Fatal(err)
	}
	// This is a future self-directed plan, not a request for the owner to decide.
	const reply = "下一步：开盘后重新看区间，再决定要不要开仓。"
	x.done.LastText = reply
	x.end(x.done, quietUse("q1", schedule.ScheduleRunQuietTool), quietResult("q1", false), quietReply(reply))
	d.setSessions("server", []proto.Session{x.done})
	if !x.quiet(x.done) {
		t.Fatal("completed scheduled turn was not quiet")
	}
	run := schedule.ScheduleRun{Kind: "routine", RefID: x.task.ID, Title: x.task.Title, At: time.Now(), Status: schedule.RunOK, MachineID: "server", SessionID: x.done.SessionID}
	run.ID = s.schedule().RecordRun(run)
	call, ok := s.schedule().QuietRunTurn(t.Context(), "server", x.done)
	if !ok {
		t.Fatal("quiet receipt missing")
	}
	s.schedule().RecordQuietRun(run, call, "server", x.done)
	if got := runByID(t, s, run.ID); !got.Quiet || got.Status != schedule.RunOK {
		t.Fatalf("run not completed quietly: %+v", got)
	}
	s.publish(t.Context())
	row := listed(t, s, "server", x.done.SessionID)
	if row.State == proto.StateNeedsYou || row.PendingInteractions != 0 {
		t.Fatalf("prose plan became Needs you: %+v", row)
	}
	if s.schedule().SessionBusy(t.Context(), "server", x.done.SessionID) {
		t.Fatal("finished prose plan is busy")
	}
	next, err := runNow(t, s, x.task.ID)
	if err != nil || next.SessionID == "" || next.SessionID == x.done.SessionID {
		t.Fatalf("next fresh run: session=%+v err=%v", next, err)
	}
	t.Logf("quiet=%v state=%s pending=%d busy=false next_fresh_session=%s", true, row.State, row.PendingInteractions, next.SessionID)
}

// An older manager's cards read off a reply's prose (an assistant chat's, or the triage model's copy of an Agent's
// question) are retired when work loads: never restored, their history cancelled, the session no longer busy.
func TestInferredCardLegacyUpgradeUnblocksFreshRun(t *testing.T) {
	for _, by := range []string{workByConversationReply, workByModel} {
		t.Run(by, func(t *testing.T) { inferredCardLegacyUpgrade(t, by) })
	}
}

func inferredCardLegacyUpgrade(t *testing.T, by string) {
	st := &scheduledReplyStore{fleetMem: newFleetMem(), workStore: &workMemStore{}}
	s, f, d := scheduledReplyFleet(t, st)
	machine, _ := s.fleetMachine("server")
	now := time.Now().UTC()
	const sid = "previous-scheduled-run"
	done := proto.Session{SessionID: sid, Cwd: machine.assistantCwd(), Status: proto.StatusDone, UpdatedAt: now}
	f.setSessions("server", done)
	d.setSessions("server", []proto.Session{done})
	task := schedule.Task{ID: "routine", Title: "Patrol", Prompt: "Check for changes.", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true, FreshEachRun: true, RunMachineID: "server", RunSessionID: sid, RunLauncher: "claude"}
	setTasks(s, task)
	w := proto.WorkState{By: by, Phase: proto.WorkBlocked, On: proto.WaitUser, TurnAt: now, InteractionID: "work_legacy_plan", Questions: []proto.Question{{Question: "再决定要不要开仓。"}}}
	e := db.SessionWork{MachineID: "server", SessionID: sid, TurnAt: now, UpdatedAt: now, InteractionID: string(w.InteractionID), Work: w}
	if err := st.PutSessionWork(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	ix := workCard("server", done, w, e.InteractionID)
	ix.Private = true // legacy inferred questions were owner-only
	if err := st.InsertInteraction(t.Context(), ix); err != nil {
		t.Fatal(err)
	}
	// A startup interaction inventory can restore the old card before work loads.
	s.restoreInteractionSnapshots(t.Context(), st, []proto.Interaction{ix}, false)
	// It leaves the old session needs_you. A manager's card on a stopped conversation no longer makes it busy
	// (#22136); the load below still retires the card.
	if row := listed(t, s, "server", sid); row.State != proto.StateNeedsYou || row.PendingInteractions != 1 {
		t.Fatalf("legacy-card reproduction did not restore the old card: %+v", row)
	}
	if !s.loadWork(t.Context()) {
		t.Fatal("upgrade work load failed")
	}
	s.publish(t.Context())
	row := listed(t, s, "server", sid)
	if row.State == proto.StateNeedsYou || row.PendingInteractions != 0 || s.schedule().SessionBusy(t.Context(), "server", sid) {
		t.Fatalf("upgrade left scheduled session blocked: %+v", row)
	}
	rec, err := st.InteractionRecord(t.Context(), ix.ID)
	if err != nil || rec == nil || rec.Status != "cancelled" {
		t.Fatalf("old pending history not cancelled: %+v %v", rec, err)
	}
	next, err := runNow(t, s, task.ID)
	if err != nil || next.SessionID == "" || next.SessionID == sid {
		t.Fatalf("next fresh run after upgrade: %+v %v", next, err)
	}
	t.Logf("legacy_history=%s state=%s pending=%d busy=false next_fresh_session=%s", rec.Status, row.State, row.PendingInteractions, next.SessionID)
}

func TestProseReplyFreshRunStillWaitsForRealApproval(t *testing.T) {
	s, f, d := scheduledReplyFleet(t, nil)
	machine, _ := s.fleetMachine("server")
	done := proto.Session{SessionID: "approval-run", Cwd: machine.assistantCwd(), Status: proto.StatusDone, UpdatedAt: time.Now()}
	f.setSessions("server", done)
	d.setSessions("server", []proto.Session{done})
	setTasks(s, schedule.Task{ID: "routine", Title: "Patrol", Prompt: "Check for changes.", Repeat: schedule.RepeatInterval, EveryMinutes: 30, Enabled: true, FreshEachRun: true, RunMachineID: "server", RunSessionID: done.SessionID, RunLauncher: "claude"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		_, _ = s.waitInteraction(ctx, proto.Interaction{ID: "real-approval", MachineID: "server", SessionID: done.SessionID, Kind: proto.IxPermission, OutwardWrite: true, Summary: "Approve the operation", ExpiresAt: time.Now().Add(time.Minute)})
	}()
	waitFor(t, "real pending approval", func() bool { _, ok := s.pendingIx("real-approval"); return ok })
	s.publish(t.Context())
	if row := listed(t, s, "server", done.SessionID); row.State != proto.StateNeedsYou {
		t.Fatalf("real approval not Needs you: %+v", row)
	}
	if !s.schedule().SessionBusy(t.Context(), "server", done.SessionID) {
		t.Fatal("real approval is not busy")
	}
	if _, err := runNow(t, s, "routine"); !errors.Is(err, schedule.ErrTaskBusy) {
		t.Fatalf("fresh run bypassed real approval: %v", err)
	}
}
