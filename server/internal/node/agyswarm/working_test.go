package agyswarm_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/agyswarm"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	workingCoordinator = "11111111-2222-4333-8444-555555555555"
	workingParser      = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	workingDocs        = "99999999-8888-4777-8666-555555555555"
	workingQuiet       = 20 * time.Minute // agysubagent.StaleRunningAfter
)

// workingSwarm is a Swarm on disk whose file times the test sets.
type workingSwarm struct {
	t       *testing.T
	root    string
	working agyswarm.Working
}

func newWorkingSwarm(t *testing.T) *workingSwarm {
	t.Helper()
	return &workingSwarm{t: t, root: t.TempDir()}
}

func (s *workingSwarm) write(at time.Time, content string, path ...string) {
	s.t.Helper()
	file := filepath.Join(append([]string{s.root}, path...)...)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		s.t.Fatal(err)
	}
	if err := os.Chtimes(file, at, at); err != nil {
		s.t.Fatal(err)
	}
}

func (s *workingSwarm) members(at time.Time, content string) {
	s.t.Helper()
	s.write(at, content, "brain", workingCoordinator, ".system_generated", "swarm", "members.json")
}

// roster writes members.json with parser and docs in these wake modes.
func (s *workingSwarm) roster(at time.Time, parser, docs string) {
	s.t.Helper()
	s.members(at, `{"members":{
		"coordinator":{"role":"coordinator","phase":"RUNNING","wake_mode":"working","conversation_id":"`+workingCoordinator+`"},
		"parser":{"role":"worker","phase":"RUNNING","wake_mode":"`+parser+`","conversation_id":"`+workingParser+`"},
		"docs":{"role":"worker","phase":"RUNNING","wake_mode":"`+docs+`","conversation_id":"`+workingDocs+`"}}}`)
}

func (s *workingSwarm) want(now time.Time, names ...string) []proto.BackgroundTask {
	s.t.Helper()
	tasks := s.working.Tasks(s.root, workingCoordinator, now, nil, nil)
	var got []string
	for _, task := range tasks {
		got = append(got, task.Description)
		if task.Kind != proto.BackgroundTaskKindAgent || task.Daemon || string(task.ID) != workingCoordinator+"/swarm/"+task.Description {
			s.t.Fatalf("task = %+v", task)
		}
	}
	if !slices.Equal(got, names) {
		s.t.Fatalf("working = %v, want %v", got, names)
	}
	return tasks
}

func TestWorkingFollowsTheRoster(t *testing.T) {
	s, start := newWorkingSwarm(t), time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	s.want(start)
	s.roster(start, "working", "mentions")
	if tasks := s.want(start.Add(time.Minute), "parser"); !tasks[0].StartedAt.Equal(start) {
		t.Fatalf("started at %v, want %v", tasks[0].StartedAt, start)
	}
	// Another member's change rewrites the roster. The worker has worked since it was first listed so.
	s.roster(start.Add(2*time.Minute), "working", "working")
	if tasks := s.want(start.Add(3*time.Minute), "docs", "parser"); !tasks[1].StartedAt.Equal(start) {
		t.Fatalf("started at %v, want %v", tasks[1].StartedAt, start)
	}
	// agy is writing the file: what it said before holds, so the session does not end for one look.
	s.members(start.Add(4*time.Minute), `{"members":{"parser":`)
	s.want(start.Add(5*time.Minute), "docs", "parser")
	s.roster(start.Add(6*time.Minute), "mentions", "all")
	s.want(start.Add(7 * time.Minute))
	s.members(start.Add(8*time.Minute), `{"members":{
		"parser":{"role":"worker","phase":"KILLED","wake_mode":"working","killed":true},
		"docs":{"role":"worker","phase":"STOPPED","wake_mode":"working"}}}`)
	s.want(start.Add(9 * time.Minute))
	s.roster(start.Add(10*time.Minute), "working", "mentions")
	s.want(start.Add(11*time.Minute), "parser")
	if err := os.RemoveAll(filepath.Join(s.root, "brain", workingCoordinator)); err != nil {
		t.Fatal(err)
	}
	s.want(start.Add(11 * time.Minute))
}

// agy left members.json saying a worker works: a killed agy writes nothing more, and a failed turn leaves it so. A long
// turn leaves the file as it was too, but writes the worker's conversation.
func TestWorkingEndsWithoutASignOfLife(t *testing.T) {
	start := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	for _, file := range [][]string{
		{"conversations", workingParser + ".db"},
		{"conversations", workingParser + ".db-wal"},
		{"brain", workingParser, ".system_generated", "logs", "transcript.jsonl"},
		{"brain", workingParser, ".system_generated", "logs", "transcript_full.jsonl"},
	} {
		t.Run(filepath.Base(file[len(file)-1]), func(t *testing.T) {
			s := newWorkingSwarm(t)
			s.roster(start, "working", "working")
			s.write(start.Add(-time.Hour), "{}\n", file...) // its last turn
			s.want(start.Add(workingQuiet), "docs", "parser")
			s.write(start.Add(2*time.Hour), "{}\n", file...)
			s.want(start.Add(2*time.Hour+workingQuiet), "parser")
			s.want(start.Add(2*time.Hour + workingQuiet + time.Second))
			// Its turn goes on after all.
			s.write(start.Add(4*time.Hour), "{}\n", file...)
			s.want(start.Add(4*time.Hour), "parser")
		})
	}
}

// The session list asks every second. A conversation with no Swarm, and one whose roster stays the same, read nothing.
func TestWorkingReadsARosterOnce(t *testing.T) {
	s, start := newWorkingSwarm(t), time.Now().Add(-time.Minute)
	if got := testing.AllocsPerRun(20, func() { s.working.Tasks(s.root, workingCoordinator, start, nil, nil) }); got > 12 {
		t.Errorf("a conversation with no Swarm allocates %.0f times a look", got)
	}
	s.roster(start, "working", "mentions")
	s.want(start.Add(30*time.Second), "parser")
	// The same file, as size and time say, with other words in it: the read kept is used.
	s.roster(start, "stopped", "mentions")
	s.want(start.Add(30*time.Second), "parser")
	s.roster(start.Add(time.Second), "stopped", "mentions")
	s.want(start.Add(30 * time.Second))
}

func TestWorkingRefusesWhatIsNotARoster(t *testing.T) {
	start := time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	s := newWorkingSwarm(t)
	s.members(start, `{"members":{"parser":{"role":"worker","phase":"RUNNING","wake_mode":"working"}}}`+string(make([]byte, 256<<10)))
	s.want(start.Add(time.Minute)) // over the size agy's roster has
	s.members(start, `{"members":`)
	s.want(start.Add(time.Minute))
	if got := s.working.Tasks(s.root, "../"+workingCoordinator, start, nil, nil); got != nil {
		t.Fatalf("an id that is a path: %v", got)
	}
	if got := s.working.Tasks("", workingCoordinator, start, nil, nil); got != nil {
		t.Fatalf("no data directory: %v", got)
	}
}

// agy is gone: its workers ended with it. That is asked only when a worker counts, the list asks every second.
func TestWorkingEndsWithItsAgy(t *testing.T) {
	s, start := newWorkingSwarm(t), time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	asked := 0
	ended := func(gone bool) func() bool { return func() bool { asked++; return gone } }
	s.roster(start, "mentions", "all")
	if got := s.working.Tasks(s.root, workingCoordinator, start, ended(true), nil); got != nil || asked != 0 {
		t.Fatalf("all wait: %v, asked %d times", got, asked)
	}
	s.roster(start.Add(time.Minute), "working", "all")
	if got := s.working.Tasks(s.root, workingCoordinator, start.Add(time.Minute), ended(true), nil); got != nil || asked != 1 {
		t.Fatalf("agy gone: %v, asked %d times", got, asked)
	}
	if got := s.working.Tasks(s.root, workingCoordinator, start.Add(time.Minute), ended(false), nil); len(got) != 1 {
		t.Fatalf("agy runs: %v", got)
	}
}

func TestAddWorkingKeepsTheRowsOwnWork(t *testing.T) {
	shell := proto.BackgroundTask{ID: "c/task-1", Kind: "shell"}
	worker := func(name string) proto.BackgroundTask {
		return proto.BackgroundTask{ID: proto.BackgroundTaskID("c/swarm/" + name)}
	}
	own := []proto.BackgroundTask{shell}
	list := []proto.Session{
		{SessionID: "agy-a", Background: own[:1:1], BackgroundWaiting: true, BackgroundStalledSince: 5},
		{SessionID: "agy-b", BackgroundWaiting: true},
		{SessionID: "agy-c", Background: []proto.BackgroundTask{shell, shell}},
	}
	agyswarm.AddWorking(list, 2, func(s proto.Session) []proto.BackgroundTask {
		if s.SessionID == "agy-b" {
			return nil
		}
		return []proto.BackgroundTask{worker("x"), worker("y")}
	})
	if a := list[0]; !slices.Equal(a.Background, []proto.BackgroundTask{shell, worker("x")}) || a.BackgroundWaiting || a.BackgroundStalledSince != 0 {
		t.Fatalf("a = %+v: up to two tasks, its waiting judged on its commands", a)
	}
	if !list[1].BackgroundWaiting || len(list[1].Background) != 0 || len(list[2].Background) != 2 || own[0] != shell || cap(own) != 1 {
		t.Fatalf("rows without room or workers changed: %+v", list[1:])
	}
}

// A managed Antigravity profile keeps its conversations to itself and shares the brain: a worker on it writes its
// database there, while its transcript may stay quiet through a long step.
func TestWorkingFindsAWorkerOnAProfile(t *testing.T) {
	s, start := newWorkingSwarm(t), time.Date(2026, 12, 18, 4, 0, 0, 0, time.UTC)
	profile, asked := t.TempDir(), 0
	dataDirs := func() []string { asked++; return []string{"", s.root, t.TempDir(), profile} }
	s.roster(start, "working", "mentions")
	s.write(start, "{}\n", "brain", workingParser, ".system_generated", "logs", "transcript.jsonl")
	at := start.Add(2 * workingQuiet)
	database := filepath.Join(profile, "conversations", workingParser+".db")
	for _, file := range []string{database, database + "-wal"} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, start, start); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(database+"-wal", at, at); err != nil {
		t.Fatal(err)
	}
	if got := s.working.Tasks(s.root, workingCoordinator, at, nil, nil); got != nil {
		t.Fatalf("without the profile's directory: %v", got)
	}
	for range 3 {
		if got := s.working.Tasks(s.root, workingCoordinator, at, nil, dataDirs); len(got) != 1 || got[0].Description != "parser" {
			t.Fatalf("the profile's database was just written: %v", got)
		}
	}
	if asked != 1 {
		t.Fatalf("data directories asked %d times, want once: where the database is is kept", asked)
	}
	if got := s.working.Tasks(s.root, workingCoordinator, at.Add(workingQuiet+time.Second), nil, dataDirs); got != nil || asked != 1 {
		t.Fatalf("its database went quiet too: %v, asked %d times", got, asked)
	}
}
