package duphints

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/dispatchmatch"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestDuplicateHints(t *testing.T) {
	task := NewTask("mac", "/code/app", "iOS 侧边栏显示扩展页面", "做 #2813", nil)
	todos := []Todo{
		NewTodo("t1", "iPad 侧边栏", "见 issues/2813", "", "", false, NewAgent("box", "", "/x", true)),
		NewTodo("t2", "iOS 侧边栏显示扩展的页面", "", "", "", false, NewAgent("box", "", "/y", true)),
		NewTodo("t3", "修登录崩溃", "", "", "", false, NewAgent("mac", "", "/code/app/ios", true)),
		NewTodo("t4", "iOS 侧边栏显示扩展页面", "", "", "", true),
	}
	sessions := []proto.Session{
		{MachineID: "mac", SessionID: "abcdef123456", Cwd: "/code/app", Title: "侧边栏扩展页面", State: proto.StateWorking},
		{MachineID: "mac", SessionID: "zzz", Cwd: "/code/app", Title: "无关的事", State: proto.StateWorking},
		{MachineID: "mac", SessionID: "yyy", Cwd: "/code/app", Title: "侧边栏扩展页面", State: proto.StateIdle},
	}
	got := strings.Join(Hints(task, NewWork(todos, sessions, nil, nil)), "\n")
	for _, want := range []string{"任务「iPad 侧边栏」（t1）也提到 #2813", "任务「iOS 侧边栏显示扩展的页面」（t2）标题相近", "Agent「侧边栏扩展页面」"} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
	for _, not := range []string{"t3", "t4", "无关", "yyy"} {
		if strings.Contains(got, not) {
			t.Errorf("has %q:\n%s", not, got)
		}
	}
	if refs := dispatchmatch.IssueRefs("修 #12 和 #2813，见 https://github.com/o/r/pull/3001"); strings.Join(refs, ",") != "#2813,#3001" {
		t.Fatalf("refs = %q", refs)
	}
}

func TestDuplicateHintsTodoPRURL(t *testing.T) {
	task := NewTask("", "", "Coordinate release", "Follow up on #1234", nil)
	for _, tc := range []struct {
		name  string
		prURL string
		done  bool
		want  bool
	}{
		{name: "open with idle agent", prURL: "https://github.com/example/project/pull/1234", want: true},
		{name: "completed", prURL: "https://github.com/example/project/pull/1234", done: true},
		{name: "different PR", prURL: "https://github.com/example/project/pull/5678"},
		{name: "no PR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			todo := NewTodo("existing", "Repair upload parser", "Improve parsing.", tc.prURL, "", tc.done,
				NewAgent("box", "idle-agent", "", true))
			hints := Hints(task, NewWork([]Todo{todo}, []proto.Session{{
				MachineID: "box", SessionID: "idle-agent", State: proto.StateIdle,
			}}, nil, nil))
			if !tc.want {
				if len(hints) != 0 {
					t.Fatalf("unexpected duplicate hints: %v", hints)
				}
				return
			}
			if len(hints) != 1 || !strings.Contains(hints[0], todo.id) || !strings.Contains(hints[0], "#1234") {
				t.Fatalf("want one hint for %s and #1234, got %v", todo.id, hints)
			}
		})
	}
}

// Two unrelated jobs started in a home are not alike for sharing it: no "same directory" hint and no lowered title
// threshold, nor between the home and a repository or scratch folder below it. A shared issue number or a very
// similar title still says duplicate there, and a repository keeps the same-directory hint.
func TestDuplicateHintsHostDirIsNoSharedDirectory(t *testing.T) {
	disk := NewTask("box", "/home/alice", "Check host disk usage", "df -h", nil)
	nginx := "Check host nginx logs" // titleSimilarity with disk.Title is between 0.4 and 0.7
	if sim := dispatchmatch.TitleSimilarity(disk.title, nginx); sim < 0.4 || sim >= 0.7 {
		t.Fatalf("fixture similarity %.2f is not in the same-directory band", sim)
	}
	todoIn := func(id, title, dir string) Todo {
		return NewTodo(id, title, "", "", "", false, NewAgent("box", id+"-s", dir, true))
	}
	sessionIn := func(id, title, dir string) proto.Session {
		return proto.Session{MachineID: "box", SessionID: id, Cwd: dir, Title: title, State: proto.StateWorking}
	}
	for _, tc := range []struct {
		name     string
		task     Task
		todo     Todo
		session  proto.Session
		isHost   func(machine, dir string) bool
		wantHint string
	}{
		{name: "same home", task: disk, todo: todoIn("t1", nginx, "/home/alice"), session: sessionIn("s1", nginx, "/home/alice")},
		{name: "home and a repository below it", task: disk, todo: todoIn("t1", nginx, "/home/alice/src/app"),
			session: sessionIn("s1", nginx, "/home/alice/src/app")},
		{name: "repository below the home and the home", task: NewTask("box", "/home/alice/src/app", disk.title, "", nil),
			todo: todoIn("t1", nginx, "/home/alice"), session: sessionIn("s1", nginx, "/home/alice")},
		{name: "home and a scratch folder below it", task: disk, todo: todoIn("t1", nginx, "/home/alice/.persona/scratch/todo_123"),
			session: sessionIn("s1", nginx, "/home/alice/.persona/scratch/todo_123")},
		{name: "temporary root", task: NewTask("box", "/tmp", disk.title, "", nil),
			todo: todoIn("t1", nginx, "/tmp/build"), session: sessionIn("s1", nginx, "/tmp")},
		{name: "the machine's own home, through its link", task: NewTask("box", "/data/home/alice", disk.title, "", nil),
			todo: todoIn("t1", nginx, "/data/home/alice"), session: sessionIn("s1", nginx, "/data/home/alice"),
			isHost: func(_, dir string) bool { return dispatchmatch.HostDir(dir, "/home/alice", "/data/home/alice") }},
		{name: "repository keeps the same-directory hint", task: NewTask("box", "/code/app", disk.title, "", nil),
			todo: todoIn("t1", nginx, "/code/app"), session: sessionIn("s1", nginx, "/code/app"), wantHint: "在同一个目录"},
		{name: "shared issue number in the home", task: NewTask("box", "/home/alice", disk.title, "see #4321", nil),
			todo:     NewTodo("t1", "Unrelated title", "issues/4321", "", "", false, NewAgent("box", "", "/home/alice", true)),
			wantHint: "也提到 #4321"},
		{name: "very similar title in the home", task: disk, todo: todoIn("t1", "Check host disk usage now", "/home/alice"),
			session: sessionIn("s1", "Check host disk usage now", "/home/alice"), wantHint: "标题相近"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sessions []proto.Session
			if tc.session.SessionID != "" {
				sessions = append(sessions, tc.session)
			}
			got := strings.Join(Hints(tc.task, NewWork([]Todo{tc.todo}, sessions, tc.isHost, nil)), "\n")
			if tc.wantHint == "" {
				if got != "" {
					t.Fatalf("unexpected duplicate hints: %s", got)
				}
				return
			}
			if !strings.Contains(got, tc.wantHint) {
				t.Fatalf("hints lack %q: %s", tc.wantHint, got)
			}
		})
	}
}
