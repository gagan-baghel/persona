package schedule

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
)

// readCountStore is the part of the root's settingsFaultStore (testkit_models_test.go) the test below uses: a memory
// store that counts reads by key and fails the reads of one key.
type readCountStore struct {
	platformtest.MemStore
	mu       sync.Mutex
	reads    map[string]int
	failRead string
}

func newSettingsFaultStore() *readCountStore { return &readCountStore{reads: map[string]int{}} }

func (st *readCountStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	st.mu.Lock()
	st.reads[key]++
	failRead := st.failRead
	st.mu.Unlock()
	if key == failRead {
		return false, errors.New("database unavailable")
	}
	return st.MemStore.Setting(ctx, key, out)
}

func (st *readCountStore) setFailRead(key string) {
	st.mu.Lock()
	st.failRead = key
	st.mu.Unlock()
}

func (st *readCountStore) readCount(key string) int {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.reads[key]
}

// granted and depsTask are the root's (schedule_grant_test.go, testkit_schedule_test.go): t with a grant for box's
// /code/app repository, given under t as it is; and a daily task an Agent made.
func granted(t Task) Task {
	t.StartGrant = &StartGrant{Kinds: []string{"box|/code/app|edit"}, Basis: t.GrantBasis(), GrantedAt: time.Now()}
	return t
}

func depsTask() Task {
	return Task{ID: "deps", Title: "Dependency update", Prompt: "Update the app's dependencies and open a PR", Repeat: RepeatDaily,
		Time: "09:00", Enabled: true, CreatedBy: "assistant"}
}

func TestScheduleRunPersistenceDoesNotReadAnotherTasksGrantModel(t *testing.T) {
	st := newSettingsFaultStore()
	s := newServiceOnST(t, newFakeHubST().withMachine(), st)
	guarded := granted(depsTask())
	setTasks(s, guarded, Task{ID: "other", Title: "Other", Prompt: "Check progress", Repeat: RepeatDaily, Time: "09:00"})
	run := ScheduleRun{RefID: "other", Status: RunFailed}
	run.ID = s.RecordRun(run)
	if run.ID == "" {
		t.Fatal("run was not recorded")
	}
	key := models.ModelRecordKey("task." + guarded.ID)
	reads := st.readCount(key)
	st.setFailRead(key)
	if _, err := s.UpdateRunResult(run, RunOK, "", true); err != nil {
		t.Fatalf("an unrelated grant model prevented saving the run result: %v", err)
	}
	if got := st.readCount(key); got != reads {
		t.Fatalf("runtime save read another task's model %d more times", got-reads)
	}
	var stored []Task
	if found, err := st.Setting(t.Context(), TasksKey, &stored); err != nil || !found {
		t.Fatalf("read saved tasks: found=%t error=%v", found, err)
	}
	if len(stored) != 2 || stored[0].LiveGrant() == nil || stored[1].LastStatus != RunOK {
		t.Fatalf("runtime persistence lost the unrelated grant or run outcome: %+v", stored)
	}
}
