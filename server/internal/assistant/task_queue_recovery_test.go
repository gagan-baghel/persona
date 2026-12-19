//go:build !assistant_shard || assistant_task

package assistant

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestAdmissionQueueRecoveryFlexibleReroutesOnRetry(t *testing.T) {
	s, f, d := supervisedQueueHub(t)
	stopSupervisionTimers(s)
	swapSampleOS(d, "darwin", 36*gib, 30*gib, 12*gib, 16*gib)
	healthyIdle(d)
	addAdmissionDevice(f, d, "spare", "Spare", "/home/spare", "")

	task := admissionPlanTask("busy", machineFlexible)
	task.PlacementConstraints = &assistantwire.PlacementConstraints{CandidateMachines: []string{"busy", "spare"}}
	plan, initial := startAdmissionRecoveryTask(t, s, *task)
	if initial.Queue == nil || initial.Queue.Key != "assistant-tasks.admission_swap_memory" || initial.Machine != "busy" {
		t.Fatalf("expected swap refusal to queue, got machine=%q queue=%+v", initial.Machine, initial.Queue)
	}
	if strings.Contains(initial.Queue.Reason, "Idle") || len(taskStartMachines(f)) != 0 {
		t.Fatalf("ineligible Idle leaked: reason=%q starts=%v", initial.Queue.Reason, taskStartMachines(f))
	}

	d.samples["spare"] = admissionSample(0.5, 16*gib, 6*gib, 2)
	recovered := retryAdmissionRecoveryTask(t, s, plan)
	if recovered.Queue != nil || recovered.Error != "" || recovered.Machine != "spare" || recovered.Cwd != "/home/spare/code/app" {
		t.Fatalf("got machine=%q cwd=%q queue=%+v error=%q", recovered.Machine, recovered.Cwd, recovered.Queue, recovered.Error)
	}
	if !slices.Equal(taskStartMachines(f), []string{"spare"}) {
		t.Fatalf("start machines = %v, want [spare]", taskStartMachines(f))
	}
	if todo := todoNow(s, recovered.TodoID); len(todo.Agents) != 1 || todo.Agents[0].MachineID != "spare" || todo.StartError != "" {
		t.Fatalf("agents=%+v error=%q", todo.Agents, todo.StartError)
	}
	assertNoSupervisionNotices(t, s, f)
}

func TestAdmissionQueueTimeoutSkipsIncompatibleRecommendations(t *testing.T) {
	missingMac2Dir := func(f *fakeHub) {
		f.nodes = map[string]nodeAnswer{"fs.stat": func(dev string, raw json.RawMessage) (any, error) {
			var a struct{ Paths []string }
			_ = json.Unmarshal(raw, &a)
			kind := "dir"
			if dev == "mac2" {
				kind = "missing"
			}
			return map[string]any{"stats": []map[string]any{{"path": a.Paths[0], "kind": kind, "missing_confirmed": kind == "missing"}}}, nil
		}}
	}
	for _, tc := range []struct {
		name        string
		addMac2     bool
		constraints *assistantwire.PlacementConstraints
		setupFake   func(*fakeHub)
		wantSub     string
		forbid      []string
	}{
		{"xcode task never recommends Linux", false, &assistantwire.PlacementConstraints{Capabilities: []string{"xcode"}}, nil, "", []string{"Idle"}},
		{"darwin os task never recommends Linux", false, &assistantwire.PlacementConstraints{OS: "darwin"}, nil, "", []string{"Idle"}},
		{"xcode task recommends compatible Mac over Linux", true, &assistantwire.PlacementConstraints{Capabilities: []string{"xcode"}}, nil, "Mac2", []string{"Idle"}},
		{"missing directory suppresses Mac2", true, &assistantwire.PlacementConstraints{Capabilities: []string{"xcode"}}, missingMac2Dir, "", []string{"Mac2", "Idle"}},
		{"missing launcher suppresses Mac2", true, &assistantwire.PlacementConstraints{Capabilities: []string{"xcode"}}, func(f *fakeHub) {
			f.zshrc = map[string][]proto.Launcher{"mac2": {{Name: "other"}}}
		}, "", []string{"Mac2", "Idle"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, d := supervisedQueueHub(t)
			stopSupervisionTimers(s)
			swapSampleOS(d, "darwin", 36*gib, 30*gib, 12*gib, 16*gib)
			healthyIdle(d)
			d.machines["idle"].System.OS = "linux"
			d.samples["idle"] = admissionSample(0.1, 16*gib, 6*gib, 1)
			if tc.addMac2 {
				addAdmissionDevice(f, d, "mac2", "Mac2", "/Users/me", "darwin")
				d.samples["mac2"] = admissionSample(1.0, 16*gib, 6*gib, 1)
			}
			if tc.setupFake != nil {
				tc.setupFake(f)
			}
			task := admissionPlanTask("busy", machineFixed)
			task.PlacementConstraints = tc.constraints
			planID, initial := startAdmissionRecoveryTask(t, s, *task)
			if initial.Queue == nil {
				t.Fatal("expected admission refusal to queue")
			}
			if err := s.patchPlanTask(t.Context(), planID, 0, func(pt *PlanTask) {
				pt.Queue.QueuedAt, pt.Queue.NextAt = time.Now().Add(-admissionQueueMaxWait-time.Minute), time.Now().Add(-time.Second)
			}); err != nil {
				t.Fatal(err)
			}
			s.sweepAdmissionQueue(t.Context())
			failed := loadAdmissionRecoveryTask(t, s, planID)
			for _, text := range []string{initial.Queue.Reason, failed.Error, todoNow(s, failed.TodoID).StartError} {
				if tc.wantSub != "" && !strings.Contains(text, tc.wantSub) {
					t.Fatalf("want %q in %q", tc.wantSub, text)
				}
				for _, bad := range tc.forbid {
					if strings.Contains(text, bad) {
						t.Fatalf("must not recommend %q in %q", bad, text)
					}
				}
			}
		})
	}
}

func TestAdmissionQueueRecoveryPinnedSignalsOnce(t *testing.T) {
	memoryPressure := func(d *resourceDevs) { busyHealthy(d); d.samples["busy"].MemUsed = 15 * gib }
	swapPressure := func(d *resourceDevs) { swapSampleOS(d, "darwin", 36*gib, 30*gib, 12*gib, 16*gib) }
	for _, tc := range []struct {
		name, key, policy string
		pressure          func(*resourceDevs)
		workspace         *TaskWorkspace
	}{
		{"fixed memory", "assistant-tasks.admission_memory", machineFixed, memoryPressure, nil},
		{"fixed macOS swap", "assistant-tasks.admission_swap_memory", machineFixed, swapPressure, nil},
		{"pinned checkout", "assistant-tasks.admission_memory", machineFlexible, memoryPressure,
			&TaskWorkspace{Mode: workspaceExisting, Existing: "/home/me/code/app"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, d := supervisedQueueHub(t)
			stopSupervisionTimers(s)
			healthyIdle(d)
			tc.pressure(d)
			task := admissionPlanTask("busy", tc.policy)
			task.Workspace = tc.workspace
			plan, first := startAdmissionRecoveryTask(t, s, *task)
			if first.Queue == nil || first.Queue.Key != tc.key || first.Queue.Attempt != 1 {
				t.Fatalf("expected first resource refusal, got %+v", first.Queue)
			}
			assertNoSupervisionNotices(t, s, f)

			second := retryAdmissionRecoveryTask(t, s, plan)
			if second.Queue == nil || second.Queue.Key != tc.key || second.Queue.Attempt != 2 || second.Machine != "busy" {
				t.Fatalf("expected repeated refusal, got machine=%q queue=%+v", second.Machine, second.Queue)
			}
			s.sendDigest(t.Context())
			notices := f.notices()
			rec := strings.TrimSpace(admissionText(s, "admission_recommend", i18n.Args{"machine": "Idle"}))
			if len(notices) != 1 || !strings.Contains(notices[0], "signal="+sigAdmissionWait) ||
				!strings.Contains(notices[0], second.Queue.Reason) || !strings.Contains(notices[0], rec) {
				t.Fatalf("expected one admission notice with %q, got %q", second.Queue.Reason, notices)
			}

			third := retryAdmissionRecoveryTask(t, s, plan)
			if third.Queue == nil || third.Queue.Attempt != 3 || !third.Queue.QueuedAt.Equal(first.Queue.QueuedAt) || third.Machine != "busy" {
				t.Fatalf("expected same queue to retry, got machine=%q queue=%+v", third.Machine, third.Queue)
			}
			s.sendDigest(t.Context())
			if len(f.notices()) != 1 || len(taskStartMachines(f)) != 0 {
				t.Fatalf("notices=%d starts=%v", len(f.notices()), taskStartMachines(f))
			}
			if todo := todoNow(s, third.TodoID); todo.DoneAt != nil || todo.StartError != "" || third.Error != "" {
				t.Fatalf("queued task became a failure: done=%v start=%q plan=%q", todo.DoneAt, todo.StartError, third.Error)
			}
		})
	}
}

func TestAdmissionQueueRecoveryTransientRefusalStaysQuiet(t *testing.T) {
	s, f, d := supervisedQueueHub(t)
	stopSupervisionTimers(s)
	busyOverloaded(d)
	healthyIdle(d)
	plan, todo := queuedStart(t, s, "busy")
	if q := plan.Tasks[0].Queue; q == nil || q.Key != "assistant-tasks.admission_load" || q.Attempt != 1 {
		t.Fatalf("expected first load refusal, got %+v", q)
	}
	s.sendDigest(t.Context())
	busyHealthy(d)
	if recovered := retryAdmissionRecoveryTask(t, s, plan.ID); recovered.Queue != nil || recovered.Error != "" {
		t.Fatalf("transient wait did not clear: queue=%+v error=%q", recovered.Queue, recovered.Error)
	}
	if !slices.Equal(taskStartMachines(f), []string{"busy"}) {
		t.Fatalf("start machines = %v, want [busy]", taskStartMachines(f))
	}
	assertNoSupervisionNotices(t, s, f)
	if current := todoNow(s, todo.ID); current.DoneAt != nil || current.StartError != "" || len(current.Agents) != 1 {
		t.Fatalf("expected one linked Agent, got done=%v error=%q agents=%+v", current.DoneAt, current.StartError, current.Agents)
	}
}

func TestAdmissionQueueRecoveryDropsNoticeAfterAdmission(t *testing.T) {
	s, f, d := supervisedQueueHub(t)
	stopSupervisionTimers(s)
	busyOverloaded(d)
	healthyIdle(d)
	plan, todo := queuedStart(t, s, "busy")
	if second := retryAdmissionRecoveryTask(t, s, plan.ID); second.Queue == nil || second.Queue.Attempt != 2 {
		t.Fatalf("expected second resource refusal, got %+v", second.Queue)
	}
	s.supervise.mu.Lock()
	pending := s.supervise.pending[todo.ID+"|"+sigAdmissionWait]
	s.supervise.mu.Unlock()
	if pending.Key == "" {
		t.Fatal("sustained refusal did not queue the supervision signal")
	}
	busyHealthy(d)
	if recovered := retryAdmissionRecoveryTask(t, s, plan.ID); recovered.Queue != nil || recovered.Error != "" {
		t.Fatalf("expected start on pinned computer, got queue=%+v error=%q", recovered.Queue, recovered.Error)
	}
	assertNoSupervisionNotices(t, s, f)
}

func TestAdmissionQueueRecoveryDeduplicatesAfterRestart(t *testing.T) {
	s, _ := newQuietServiceOn(t, &memStore{})
	stopSupervisionTimers(s)
	ctx, now := t.Context(), time.Now()
	g := superviseSignal{Todo: "todo_example", Kind: sigAdmissionWait, Key: "plan_example@first-wait", At: now}
	entry := prompts.SuperviseEntry{ID: g.Todo, Kind: g.Kind, Detail: "Memory is low."}
	s.signal(g)
	if entries, _, _, err := s.reserveSupervision(ctx, []prompts.SuperviseEntry{entry}, []superviseSignal{g}, now); err != nil || len(entries) != 1 {
		t.Fatalf("initial reservation returned %d entries, %v", len(entries), err)
	}
	s.supervise.dedupMu.Lock()
	s.ackLeaderSourceDedup(ctx, []superviseSignal{g})
	s.supervise.dedupMu.Unlock()
	s.ackSupervisePending([]superviseSignal{g})

	simulateSupervisionRestart(t, s)
	g.Detail, entry.Detail = "Swap is full.", "Swap is full."
	s.signal(g)
	if entries, _, _, err := s.reserveSupervision(ctx, []prompts.SuperviseEntry{entry}, []superviseSignal{g}, now.Add(time.Minute)); err != nil || len(entries) != 0 {
		t.Fatalf("acknowledged episode repeated after restart: %d entries, %v", len(entries), err)
	}
}

func addAdmissionDevice(f *fakeHub, d *resourceDevs, id, name, home, osName string) {
	f.mu.Lock()
	f.devices = append(f.devices, Device{ID: id, Name: name, Home: home, Online: true, Reachable: true})
	f.sessions[id] = nil
	f.mu.Unlock()
	d.add(id, name)
	d.machines[id] = admissionMachine(8)
	d.machines[id].System.OS = osName
}

func assertNoSupervisionNotices(t *testing.T, s *Service, f *fakeHub) {
	t.Helper()
	s.sendDigest(t.Context())
	if notices := f.notices(); len(notices) != 0 {
		t.Fatalf("unexpected supervision notice: %q", notices)
	}
}

func startAdmissionRecoveryTask(t *testing.T, s *Service, task PlanTask) (string, PlanTask) {
	t.Helper()
	ctx, now := t.Context(), time.Now().UTC()
	plan := &TaskPlan{ID: "plan_admission_recovery", Conversation: "conv1", State: planStarted, CreatedAt: now, UpdatedAt: now}
	todo, err := s.createTodo(ctx, task.Title, task.Prompt, plan.Conversation, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.superviseTodo(ctx, todo.ID, plan.Conversation, nil, 0)
	task.TodoID = todo.ID
	plan.Tasks = []PlanTask{task}
	if err := s.savePlan(ctx, plan); err != nil {
		t.Fatal(err)
	}
	s.startPlanTask(plan.ID, plan.Conversation, 0, task, false)
	return plan.ID, loadAdmissionRecoveryTask(t, s, plan.ID)
}

func retryAdmissionRecoveryTask(t *testing.T, s *Service, plan string) PlanTask {
	t.Helper()
	ctx := t.Context()
	if err := s.patchPlanTask(ctx, plan, 0, func(task *PlanTask) { task.Queue.NextAt = time.Now().Add(-time.Second) }); err != nil {
		t.Fatal(err)
	}
	s.sweepAdmissionQueue(ctx)
	waitFor(t, "the admission retry to settle", func() bool { return s.taskStarting.Load() == 0 })
	return loadAdmissionRecoveryTask(t, s, plan)
}

func loadAdmissionRecoveryTask(t *testing.T, s *Service, plan string) PlanTask {
	t.Helper()
	loaded, err := s.loadPlan(t.Context(), plan)
	if err != nil {
		t.Fatal(err)
	}
	return loaded.Tasks[0]
}
