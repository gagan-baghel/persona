package schedule

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/briefingadapt"
	"github.com/nwverse/persona/server/internal/assistant/scheduledrun"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestBriefingWaitIdentityAndCalendar(t *testing.T) {
	zone := time.FixedZone("owner", -4*3600)
	due := time.Date(2026, 12, 14, 9, 0, 0, 0, zone)
	task := Task{ID: "daily", Enabled: true, Facts: true, Repeat: RepeatDaily, Time: "09:00"}
	first := NewScheduledDispatchWait(task, due, due, due)
	later := NewScheduledDispatchWait(task, due.UTC(), due.Add(time.Minute), due)
	if first.ID != later.ID || first.Dispatch.StartedAt.Equal(later.Dispatch.StartedAt) || !task.briefingSlot(due.Add(dailyCatchUp), zone).IsZero() {
		t.Fatal("the admission clock changed the occurrence or widened its window")
	}
	task.Repeat, task.Cron = RepeatCron, "*/5 * * * *"
	if got := task.briefingSlot(due.Add(12*time.Minute), zone); !got.Equal(due.Add(10 * time.Minute)) {
		t.Fatalf("manual tap selected the wrong cron slot: %v", got)
	}
	task.ArmedAt = due.Add(11 * time.Minute)
	if !task.briefingSlot(due.Add(12*time.Minute), zone).IsZero() {
		t.Fatal("a retimed rule adopted an occurrence before it was armed")
	}
}

func TestBriefingConfirmedUnsentKeepsFirstDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		session := proto.Session{MachineID: "mac", SessionID: "chat-1", Assistant: true, Status: proto.StatusDone, State: proto.StateIdle}
		_, transient, base := newTransientHarness(t, "morning", ctx, session)
		host := briefingTestHost{transient}
		base.SetLocation(time.UTC)
		recorder := &briefingRecorder{}
		component := NewWithFeatures(host, recorder, nil, host.PushRoutine)
		component.SetTransientRetryPolicy(1, 0, time.Second, time.Second, 0, 0)
		due := time.Now().UTC()
		task := Task{ID: "morning", Prompt: "Review", Repeat: RepeatDaily, Time: due.Format("15:04"), Facts: true,
			Enabled: true, MachineID: session.MachineID, SessionID: session.SessionID}
		if err := base.MemStore().PutSetting(ctx, TasksKey, []Task{task}); err != nil {
			t.Fatal(err)
		}
		host.sendErrs = []error{rpc.NotSent(errors.New("HTTP 503 Service Unavailable"))}
		component.RunDue(ctx, due.Add(time.Second))
		<-time.After(3 * time.Second)
		synctest.Wait()
		_, keys := host.sendRecords()
		if len(keys) != 2 || keys[0] != keys[1] || keys[0] == "" || len(recorder.sent) != 1 || recorder.sent[0].Retried || !recorder.sent[0].Due.Equal(due) {
			t.Fatalf("a refused send consumed the first delivery: %v %+v", keys, recorder)
		}
	})
}

func TestBriefingPostgresOverlappingTriggers(t *testing.T) {
	for _, mode := range []string{"manual-first", "scheduled-first", "during-send", "competing-writers"} {
		t.Run(mode, func(t *testing.T) {
			store, task := kernelFixture(t)
			ctx := t.Context()
			zone := time.FixedZone("owner", 5*3600+1800)
			due := time.Now().In(zone).Truncate(time.Minute)
			task.Repeat, task.Time, task.Facts = RepeatDaily, due.Format("15:04"), true
			task.At, task.EveryMinutes = time.Time{}, 0
			task.Weekdays = []int{(int(due.Weekday())+6)%7 + 1}
			task.Inbox, task.InboxSource, task.InboxFolder = InboxEvery, "notes", "daily"
			task.Delivery = &TaskDelivery{Channel: "feishu", ChatID: "chat", ThreadID: "thread"}
			if err := store.PutSetting(ctx, TasksKey, []Task{task}); err != nil {
				t.Fatal(err)
			}
			first, firstHost := kernelManager(t, store, task)
			second, secondHost := kernelManager(t, store, task)
			firstHost.base.SetLocation(zone)
			secondHost.base.SetLocation(zone)
			secondHost.sendFn = func(busyCallRecord) error { return context.DeadlineExceeded }
			firstBrief, secondBrief := &briefingRecorder{}, &briefingRecorder{}
			first.briefing, second.briefing = firstBrief, secondBrief
			manual := func(manager *Component) { _, _ = manager.RunTaskNow(ctx, task.ID, due.Add(12*time.Second).UTC()) }
			scheduled := func() { first.RunDue(ctx, due.Add(5*time.Second)); first.WaitInflight() }
			switch mode {
			case "manual-first":
				manual(first)
				scheduled()
			case "scheduled-first":
				scheduled()
				manual(first)
			case "during-send":
				firstHost.beforeSend = func() {
					if _, err := first.RunTaskNow(ctx, task.ID, due.Add(12*time.Second)); !errors.Is(err, ErrTaskBusy) {
						t.Errorf("manual tap displaced an active lease: %v", err)
					}
				}
				scheduled()
			case "competing-writers":
				var workers sync.WaitGroup
				workers.Go(scheduled)
				workers.Go(func() { manual(second) })
				workers.Wait()
			}
			kernelWriter(t, store)
			restarted, after := kernelManager(t, store, task)
			after.base.SetLocation(time.UTC)
			restarted.briefing = &briefingRecorder{}
			if !restarted.RestoreDelayedWaits(ctx) {
				t.Fatal("could not restore dispatches")
			}
			restarted.WaitInflight()
			manual(restarted)
			after.base.SetLocation(zone)
			restarted.RunDue(ctx, due.Add(time.Minute))
			restarted.WaitInflight()
			runs := busyTaskRuns(restarted, task.ID)
			if sends := firstHost.sendCount() + secondHost.sendCount() + after.sendCount(); sends != 1 || firstBrief.prepared+secondBrief.prepared != 1 ||
				len(runs) != 1 || !runs[0].Due.Equal(due) || !runs[0].DeliveryUnknown || runs[0].Phase != assistantwire.ScheduleUnconfirmed {
				t.Fatalf("lost reply was replayed or retimed: sends=%d runs=%+v", sends, runs)
			}
			calls := append(firstHost.sendCalls(), secondHost.sendCalls()...)
			if len(calls) != 1 || calls[0].params["once_id"] != scheduledrun.DispatchOnceID(task.ID, due, due) {
				t.Fatal("node identity depended on the tap, offset or dispatch time")
			}
			got := restarted.sched.Tasks[0]
			if got.Time != task.Time || !slices.Equal(got.Weekdays, task.Weekdays) || got.Delivery == nil || *got.Delivery != *task.Delivery ||
				!got.Enabled || !got.Facts || got.SessionID != task.SessionID || got.Inbox != task.Inbox || got.InboxSource != task.InboxSource || got.InboxFolder != task.InboxFolder {
				t.Fatalf("schedule changed: %+v", got)
			}
		})
	}
}

func TestBriefingPostgresLegacyRollover(t *testing.T) {
	ctx := t.Context()
	store := scheduleStore(t)
	kernelWriter(t, store)
	profile := map[string]string{"timezone": "Asia/Tokyo", "todos_v2_quiet_hours": "22:00-08:00"}
	t.Cleanup(func() {
		if err := store.PutSetting(context.Background(), settings.ProfileKey, nil); err != nil {
			t.Error(err)
		}
	})
	zone, err := time.LoadLocation(profile["timezone"])
	if err != nil {
		t.Fatal(err)
	}
	due := time.Date(2026, 12, 14, 7, 45, 0, 0, zone)
	legacy := Routine{ID: "morning", Title: "My day", Prompt: "Read my calendar", Time: "07:45", Weekdays: []int{1, 3},
		Enabled: true, Facts: true, LastRun: due.Add(-7 * 24 * time.Hour), LastSessionID: "previous"}
	off := legacy
	off.ID, off.Enabled = "evening", false
	if err := store.PutSettings(ctx, map[string]any{RoutinesKey: []Routine{legacy, off}, settings.ProfileKey: profile, DelayedWaitsKey: DelayedWaitDoc{}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		manager, host := kernelManager(t, store, Task{ID: legacy.ID})
		host.base.SetLocation(zone)
		got := manager.sched.Tasks[0]
		if got.ID != legacy.ID || got.Prompt != legacy.Prompt || got.Time != legacy.Time || !got.LastRun.Equal(legacy.LastRun) ||
			got.LastSessionID != legacy.LastSessionID || !slices.Equal(got.Weekdays, legacy.Weekdays) || !got.Facts || !got.Enabled || manager.sched.Tasks[1].Enabled {
			t.Fatalf("legacy schedule was replaced: %+v", manager.sched.Tasks)
		}
		if slot := got.briefingSlot(due.Add(time.Minute).UTC(), zone); !slot.Equal(due) || slot.Location() != time.UTC || !got.briefingSlot(due.AddDate(0, 0, 1), zone).IsZero() {
			t.Fatalf("wrong local schedule: %v", slot)
		}
		if manager.MorningFactsDue(ctx, 2) || !manager.MorningFactsDue(ctx, 1) || !manager.sched.Tasks[1].briefingSlot(due, zone).IsZero() {
			t.Fatal("weekday or switch lost during upgrade")
		}
		var saved map[string]string
		if _, err := store.Setting(ctx, settings.ProfileKey, &saved); err != nil || !maps.Equal(saved, profile) {
			t.Fatalf("profile changed: %+v, %v", saved, err)
		}
		window, ok := settings.ParseQuietHours(saved["todos_v2_quiet_hours"])
		if !ok || !window.Contains(due) || window.Contains(due.Add(15*time.Minute)) {
			t.Fatal("local quiet window changed during upgrade")
		}
	}
}

func TestBriefingPostgresRestartWhileClaimed(t *testing.T) {
	ctx := t.Context()
	store, task := kernelFixture(t)
	task.Facts = true
	task.Started(time.Now())
	wait := NewScheduledDispatchWait(task, task.At, task.LastRun, task.At)
	wait.Dispatch.RunManual = true
	task.advanceInterval(task.LastRun)
	if err := store.PutSettings(ctx, map[string]any{TasksKey: []Task{task}, DelayedWaitsKey: DelayedWaitDoc{Waits: []DelayedWait{wait}}}); err != nil {
		t.Fatal(err)
	}
	old, _ := kernelManager(t, store, task)
	if _, claimed, err := old.claimScheduledWait(ctx, wait.ID, "old", time.Now()); !claimed || err != nil {
		t.Fatalf("claim: %t %v", claimed, err)
	}
	kernelWriter(t, store)
	if old.ClaimFallbackReceipt(ctx, "stale") {
		t.Fatal("superseded lease admitted an outbound delivery")
	}
	for range 2 {
		manager, host := kernelManager(t, store, task)
		if !manager.RestoreDelayedWaits(ctx) {
			t.Fatal("restore failed")
		}
		manager.WaitInflight()
		_, err := manager.RunTaskNow(ctx, task.ID, time.Now())
		runs := busyTaskRuns(manager, task.ID)
		if !errors.Is(err, ErrTaskBusy) || host.sendCount() != 0 || len(runs) != 1 || !runs[0].Manual || !runs[0].DeliveryUnknown || !runs[0].Due.Equal(wait.Dispatch.Due) {
			t.Fatalf("uncertain send was not fenced: %v %+v", err, runs)
		}
	}
}

func TestBriefingPostgresDeliveredBeforeRestart(t *testing.T) {
	ctx := t.Context()
	store, task := kernelFixture(t)
	due := time.Now().UTC().Truncate(time.Minute)
	task.Repeat, task.Time, task.Facts = RepeatDaily, due.Format("15:04"), true
	task.At, task.EveryMinutes = time.Time{}, 0
	task.Started(due.Add(5 * time.Second))
	task.ended(RunOK, "", task.LastRun)
	run := ScheduleRun{ID: "delivered", RefID: task.ID, Kind: task.Kind(), At: task.LastRun, Of: task.LastRun,
		Due: due.In(time.FixedZone("old", 5400)), MachineID: task.MachineID, SessionID: task.SessionID, Status: RunOK}
	wait := NewScheduledDispatchWait(task, due, task.LastRun, due)
	wait.ID = scheduledrun.DispatchWaitID(task.ID, due, task.LastRun)
	if err := store.PutSettings(ctx, map[string]any{TasksKey: []Task{task}, RunsKey: []ScheduleRun{run}, DelayedWaitsKey: DelayedWaitDoc{Waits: []DelayedWait{wait}}}); err != nil {
		t.Fatal(err)
	}
	kernelWriter(t, store)
	manager, host := kernelManager(t, store, task)
	host.base.SetLocation(time.UTC)
	if !manager.RestoreDelayedWaits(ctx) {
		t.Fatal("could not restore legacy wait")
	}
	manager.RunDue(ctx, due.Add(time.Minute))
	manager.WaitInflight()
	got, err := manager.RunTaskNow(ctx, task.ID, due.Add(2*time.Minute))
	if err != nil || got.SessionID != task.SessionID || host.sendCount() != 0 || len(busyTaskRuns(manager, task.ID)) != 1 {
		t.Fatalf("legacy result was lost or sent twice: %+v, %v, sends=%d", got, err, host.sendCount())
	}
}

type lostReceiptReply struct{ *db.DB }

func (store lostReceiptReply) CompareSettingRevision(ctx context.Context, key string, rev int64, value any) (int64, bool, error) {
	next, saved, err := store.DB.CompareSettingRevision(ctx, key, rev, value)
	if key == BriefFallbacksKey && saved {
		return 0, false, context.DeadlineExceeded
	}
	return next, saved, err
}

func TestBriefingPostgresReceiptCommitWithoutReply(t *testing.T) {
	store, task := kernelFixture(t)
	ctx := t.Context()
	key := task.ID + "@" + task.At.UTC().Format(time.RFC3339Nano)
	first, host := kernelManager(t, store, task)
	host.store = lostReceiptReply{store}
	if first.ClaimFallbackReceipt(ctx, key) || first.ClaimFallbackReceipt(ctx, key) {
		t.Fatal("missing acknowledgment authorized delivery")
	}
	restarted, _ := kernelManager(t, store, task)
	if restarted.ClaimFallbackReceipt(ctx, key) || !restarted.ClaimFallbackReceipt(ctx, "sent:push:"+key) {
		t.Fatal("restart lost the committed receipt or suppressed a separate destination")
	}
}

func TestBriefingManualReturnsExistingResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		session := proto.Session{MachineID: "mac", SessionID: "chat-1", Assistant: true, Status: proto.StatusDone, State: proto.StateIdle}
		_, transient, base := newTransientHarness(t, "morning", ctx, session)
		host := briefingTestHost{transient}
		base.SetLocation(time.UTC)
		recorder := &briefingRecorder{}
		component := NewWithFeatures(host, recorder, nil, host.PushRoutine)
		due := time.Now().UTC()
		task := Task{ID: "morning", Prompt: "Review", Repeat: RepeatDaily, Time: due.Format("15:04"), Facts: true,
			Enabled: true, MachineID: session.MachineID, SessionID: session.SessionID}
		if err := base.MemStore().PutSetting(ctx, TasksKey, []Task{task}); err != nil {
			t.Fatal(err)
		}
		ask := proto.Item{ID: "ask", Role: "user", Kind: proto.KindText}
		host.onSend = func(_ int, args map[string]any) error {
			ask.Source = args["message_source"].(*proto.MessageSource)
			ask.Text = args["text"].(string)
			return nil
		}
		got, err := component.RunTaskNow(ctx, task.ID, due.Add(time.Second))
		if err != nil || got.SessionID != session.SessionID {
			t.Fatalf("manual dispatch failed: %+v %v", got, err)
		}
		component.RunDue(ctx, due.Add(2*time.Second))
		host.finishTurn(session, ask, false)
		restarted := NewWithFeatures(host, recorder, nil, host.PushRoutine)
		got, err = restarted.RunTaskNow(ctx, task.ID, due.Add(time.Minute))
		if sends, _ := host.sendRecords(); err != nil || got.SessionID != session.SessionID || len(sends) != 1 || recorder.prepared != 1 || len(recorder.sent) != 1 ||
			!recorder.sent[0].Manual || !recorder.sent[0].Due.Equal(due) || len(recorder.reached) != 1 {
			t.Fatalf("duplicate result: %+v %v sends=%d recorder=%+v", got, err, len(sends), recorder)
		}
	})
}

func TestBriefingManualDoesNotDisplacePendingDispatch(t *testing.T) {
	store, task := kernelFixture(t)
	ctx := t.Context()
	due := time.Now().UTC().Truncate(time.Minute)
	task.Repeat, task.Time, task.Report = RepeatDaily, due.Format("15:04"), true
	task.At, task.EveryMinutes = time.Time{}, 0
	task.Started(due.Add(time.Second))
	wait := NewScheduledDispatchWait(task, due, task.LastRun, due)
	if err := store.PutSettings(ctx, map[string]any{TasksKey: []Task{task}, DelayedWaitsKey: DelayedWaitDoc{Waits: []DelayedWait{wait}}}); err != nil {
		t.Fatal(err)
	}
	manager, host := kernelManager(t, store, task)
	host.base.SetLocation(time.UTC)
	manager.briefing = &briefingRecorder{}
	if _, err := manager.RunTaskNow(ctx, task.ID, due.Add(3*time.Second)); !errors.Is(err, ErrTaskBusy) || host.sendCount() != 0 {
		t.Fatalf("manual run displaced the pending dispatch: %v", err)
	}
	if !manager.RestoreDelayedWaits(ctx) {
		t.Fatal("restore failed")
	}
	manager.WaitInflight()
	if host.sendCount() != 1 || !manager.sched.Tasks[0].LastRun.Equal(task.LastRun) {
		t.Fatal("pending occurrence did not retain its original admission")
	}
}

type briefingLogHost struct {
	*kernelTestHost
	logs []string
}

func (h *briefingLogHost) Logf(format string, args ...any) {
	h.logs = append(h.logs, fmt.Sprintf(format, args...))
}

func TestBriefingPostgresDeliveryEvidence(t *testing.T) {
	store, task := kernelFixture(t)
	ctx := t.Context()
	if err := store.PutSetting(ctx, BriefFallbacksKey, map[string]time.Time{}); err != nil {
		t.Fatal(err)
	}
	id := briefingadapt.FallbackID(task.ID, task.At)
	key, mirror := "sent:push:"+id, "sent:mirror:"+id
	component, host := kernelManager(t, store, task)
	logged := &briefingLogHost{kernelTestHost: host}
	component.host = logged
	check := func(want string) {
		t.Helper()
		for _, line := range logged.logs {
			if strings.Contains(line, key) && strings.Contains(line, want) {
				logged.logs = nil
				return
			}
		}
		t.Fatalf("missing %q in %v", want, logged.logs)
	}

	// A stale writer must not reserve a receipt. A successor can still submit.
	kernelWriter(t, store)
	if component.ClaimFallbackReceipt(ctx, key) {
		t.Fatal("stale writer admitted a delivery")
	}
	check("receipt=not_submitted")
	first := NewWithFeatures(logged, nil, nil, host.PushRoutine)
	attach := func(c *Component) *briefingadapt.Runner {
		r := briefingadapt.New(nil, logged.Logf, nil, nil, nil, nil, nil, c, nil, nil, nil)
		r.SetTaskRun(task.ID, &modapi.BriefRun{Facts: &modapi.BriefSnapshot{At: task.At}})
		r.Sent(modapi.BriefScheduleRun{RefID: task.ID, SessionID: task.SessionID, Due: task.At})
		return r
	}
	runner := attach(first)
	_, receipt, blocked := runner.ClaimPush(task.SessionID, "en", true)
	if blocked || receipt != key {
		t.Fatalf("unexpected push reservation %q after takeover", receipt)
	}
	check("receipt=committed delivery=unknown")
	records := 0
	after := runner.ObservePush(receipt, func(_ context.Context, _ assistantwire.NotifyResult, err error) {
		if errors.Is(err, context.DeadlineExceeded) {
			records++
		}
	})
	after(ctx, assistantwire.NotifyResult{}, context.DeadlineExceeded)
	check("delivery=unknown timeout=true")
	if _, _, blocked := runner.ClaimPush(task.SessionID, "en", true); !blocked || records != 1 {
		t.Fatalf("timeout allowed another push or lost the notification record: %d", records)
	}

	// An old writer knows only the timestamp map. It must retain this key
	// while claiming another channel, even if it crashes before sending.
	var receipts map[string]time.Time
	rev, _, err := store.SettingWithRevision(ctx, BriefFallbacksKey, &receipts)
	if err != nil || len(receipts) != 1 || receipts[key].IsZero() {
		t.Fatalf("legacy receipt: %v %v", receipts, err)
	}
	receipts[mirror] = task.At
	rev, saved, err := store.CompareSettingRevision(ctx, BriefFallbacksKey, rev, receipts)
	if err != nil || !saved {
		t.Fatalf("legacy write: %v %v", saved, err)
	}
	restarted := NewWithFeatures(logged, nil, nil, host.PushRoutine)
	if _, _, blocked := attach(restarted).ClaimPush(task.SessionID, "en", true); !blocked || first.ClaimFallbackReceipt(ctx, mirror) {
		t.Fatal("replay sent again")
	}
	check("receipt=existing")
	var got map[string]time.Time
	gotRev, _, err := store.SettingWithRevision(ctx, BriefFallbacksKey, &got)
	if err != nil || gotRev != rev || !maps.Equal(got, receipts) {
		t.Fatalf("duplicate rewrote receipts: rev=%d map=%v err=%v", gotRev, got, err)
	}
}
