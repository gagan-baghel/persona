package schedule

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/prompts"
)

// A run that ends after a newer run or skip of its task started is history only: the slow 09:01 run (an assistant
// that takes a while to give up) records its failure after the 11:00 skip, and the task still says skipped (#556).
func TestALateRunDoesNotOverwriteANewerStatus(t *testing.T) {
	f := newFakeHubL4()
	f.settings = &settingsL4{Timezone: "Asia/Shanghai"}
	h := newStorelessL4(t, f)
	loc, _ := time.LoadLocation("Asia/Shanghai")
	at := func(hh, mm int) time.Time { return time.Date(2026, 10, 26, hh, mm, 0, 0, loc) }
	setTasks(h, Task{ID: "r", Title: "早报", Prompt: "x", Repeat: RepeatDaily, Time: "09:00", Enabled: true,
		LastRun: at(11, 0).UTC(), LastStatus: RunSkipped, LastError: "Persona 停机，错过了时间"})

	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "r", Status: RunFailed, Error: "assistant machine is not configured", Of: at(9, 1).UTC()})
	r, _ := taskByID(h, "r")
	if r.LastStatus != RunSkipped || r.LastError != "Persona 停机，错过了时间" {
		t.Fatalf("the late run overwrote the newer status: %+v", r)
	}
	sc := h.LoadSchedule(context.Background())
	sc.Mu.Lock()
	n := len(sc.Runs)
	sc.Mu.Unlock()
	if n != 1 {
		t.Fatalf("the late run is not in the history: %d runs", n)
	}
	// The run of the current LastRun, and "Run now" (started after it), do set it.
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "r", Status: RunOK, SessionID: "s2", Of: at(11, 0).UTC()})
	if r, _ := taskByID(h, "r"); r.LastStatus != RunOK || r.LastSessionID != "s2" {
		t.Fatalf("the latest run's status: %+v", r)
	}
	h.RecordRun(ScheduleRun{Kind: "routine", RefID: "r", Status: RunFailed, Error: "x", Manual: true, Of: at(11, 30).UTC()})
	if r, _ := taskByID(h, "r"); r.LastStatus != RunFailed {
		t.Fatalf("立即运行 after it: %+v", r)
	}
}

// A hub set up before kept its morning / evening briefing prompts as they were saved: one byte for byte an earlier default gets the
// current default when the schedule is read, so the morning briefing puts what waits on the owner first. One the owner changed,
// even by a character, and another task holding the old text, are left alone.
func TestUpgradeDefaultRoutines(t *testing.T) {
	formerM, formerE := prompts.FormerMorningRoutines(), prompts.FormerEveningRoutines()
	edited := formerM[0] + "\n另外提醒我喝水。"
	tasks := []Task{
		{ID: "morning", Repeat: RepeatDaily, Prompt: formerM[0]},
		{ID: "evening", Repeat: RepeatDaily, Prompt: formerE[0]},
		{ID: "rt_mine", Repeat: RepeatDaily, Prompt: formerM[1]},
	}
	if !UpgradeDefaultRoutines(tasks) {
		t.Fatal("nothing upgraded")
	}
	if tasks[0].Prompt != prompts.RenderMorningRoutine() || tasks[1].Prompt != prompts.RenderEveningRoutine() {
		t.Fatalf("the defaults are current: %q / %q", tasks[0].Prompt, tasks[1].Prompt)
	}
	if tasks[2].Prompt != formerM[1] {
		t.Fatal("another task holding the old text is not the default one: left alone")
	}
	if UpgradeDefaultRoutines(tasks) {
		t.Fatal("current prompts are not upgraded again")
	}
	mine := []Task{{ID: "morning", Repeat: RepeatDaily, Prompt: edited}, {ID: "evening", Repeat: RepeatDaily, Prompt: formerE[0] + " "}}
	if UpgradeDefaultRoutines(mine) || mine[0].Prompt != edited {
		t.Fatalf("an edited prompt is never touched: %q", mine[0].Prompt)
	}
	for _, p := range append(formerM, formerE...) {
		if !strings.HasPrefix(p, "给我今天的早报") && !strings.HasPrefix(p, "今天的晚间回顾") {
			t.Fatalf("a former default is what hubs saved: %q", p)
		}
	}
}

func TestStoredMorningBriefingUpgrade(t *testing.T) {
	raw, err := os.ReadFile("../../compat/routine_morning_former4.md")
	if err != nil {
		t.Fatal(err)
	}
	previous := strings.TrimSuffix(string(raw), "\n")
	custom := previous + " "
	for _, tc := range []struct {
		name       string
		prompt     string
		wantPrompt string
		wantFacts  bool
	}{
		{name: "previous default", prompt: previous, wantPrompt: prompts.RenderMorningRoutine(), wantFacts: true},
		{name: "edited by one byte", prompt: custom, wantPrompt: custom},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			store := &flakyScheduleStore{data: map[string][]byte{}}
			task := Task{ID: "morning", Title: "My morning", Repeat: RepeatDaily, Time: "08:45", Prompt: tc.prompt}
			if err := store.PutSetting(ctx, TasksKey, []Task{task}); err != nil {
				t.Fatal(err)
			}
			h := newServiceOnL4(t, newFakeHubL4(), store)
			if got, ok := taskByID(h, task.ID); !ok || got.Prompt != tc.wantPrompt || got.Facts != tc.wantFacts {
				t.Fatalf("loaded morning: found %t, facts %t, prompt %q", ok, got.Facts, got.Prompt)
			}
			var saved []Task
			if _, err := store.Setting(ctx, TasksKey, &saved); err != nil {
				t.Fatal(err)
			}
			if len(saved) != 1 || saved[0].Prompt != tc.wantPrompt || saved[0].Facts != tc.wantFacts ||
				saved[0].Title != task.Title || saved[0].Time != task.Time || saved[0].Enabled != task.Enabled {
				t.Fatalf("saved schedule: %+v", saved)
			}
		})
	}
}

func TestDefaultMorningBriefingReadsCalendarWithoutScheduling(t *testing.T) {
	prompt := prompts.RenderMorningRoutine()
	if !strings.Contains(prompt, "今天的日程（飞书日历 + iPhone 日历，合并去重）") || !strings.Contains(prompt, "需要准备的会") {
		t.Fatalf("morning briefing must summarize today's calendar and flag meetings that need prep: %q", prompt)
	}
	if strings.Contains(prompt, "schedule_followup") {
		t.Fatalf("the default morning briefing must not schedule meeting prep: %q", prompt)
	}
}

// The root's helpers in schedule_test.go these tests use; the root keeps them for its tests that stay.

// flakyScheduleStore keeps settings in memory; reads fail while failRead is set.
type flakyScheduleStore struct {
	// The root embedded noPlans: no test here reaches a plan, the feed, a placement or a model routing.
	platform.Store
	mu       sync.Mutex
	failRead bool
	data     map[string][]byte
	puts     int
}

func (s *flakyScheduleStore) Setting(_ context.Context, key string, out any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failRead {
		return false, errors.New("database unavailable")
	}
	b, ok := s.data[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(b, out)
}

func (s *flakyScheduleStore) PutSetting(_ context.Context, key string, v any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.data[key] = b
	s.puts++
	return nil
}

// failReads sets whether reads fail and starts counting writes again; the service's goroutines use the store
// meanwhile, so the test goes through the lock too.
func (s *flakyScheduleStore) failReads(fail bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failRead, s.puts = fail, 0
}
