package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/link"
)

// newWindowsEnv is fakeEnv as a Windows computer: this build is a (fake) console program, schtasks answers through
// tasks, which says whether the task is registered.
func newWindowsEnv(t *testing.T) (*fakeEnv, *bool) {
	t.Helper()
	f := newFakeEnv(t)
	f.goos, f.user = "windows", `PC\me & co`
	self := filepath.Join(t.TempDir(), "persona-link.exe")
	if err := os.WriteFile(self, fakePE(peSubsystemConsole), 0o755); err != nil {
		t.Fatal(err)
	}
	f.exe = func() (string, error) { return self, nil }
	registered := new(bool)
	f.onCommand = func(call string) (string, error) {
		switch {
		case strings.HasPrefix(call, "schtasks /Query"):
			if !*registered {
				return "ERROR: The system cannot find the file specified.", errors.New("exit status 1")
			}
			return `"\Persona Link","N/A","Running"`, nil
		case strings.HasPrefix(call, "schtasks /Create"):
			*registered = true
		case strings.HasPrefix(call, "schtasks /Delete"):
			*registered = false
		}
		return "", nil
	}
	return f, registered
}

func TestTaskXML(t *testing.T) {
	x := taskXML(`PC\me & co`, `C:\Users\me & co\.persona\bin\persona-link-service.exe`, "supervise",
		time.Date(2026, 11, 4, 9, 30, 5, 0, time.Local))
	for _, want := range []string{
		`<LogonTrigger>
      <UserId>PC\me &amp; co</UserId>
    </LogonTrigger>`,
		`<LogonType>InteractiveToken</LogonType>`,
		`<RunLevel>LeastPrivilege</RunLevel>`,
		`<Interval>PT5M</Interval>`,
		`<StartBoundary>2026-11-04T09:30:05</StartBoundary>`,
		`<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>`,
		`<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>`,
		`<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>`,
		`<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`,
		`<Priority>5</Priority>`,
		`<Command>C:\Users\me &amp; co\.persona\bin\persona-link-service.exe</Command>`,
		`<Arguments>supervise</Arguments>`,
	} {
		if !strings.Contains(x, want) {
			t.Errorf("task lacks %s:\n%s", want, x)
		}
	}
	if strings.Contains(x, "RestartOnFailure") {
		t.Error("RestartOnFailure does not restart a program that exited; the time trigger does")
	}
}

func TestUTF16File(t *testing.T) {
	path := filepath.Join(t.TempDir(), "task.xml")
	s := "<Task><Command>C:\\Users\\张三\\.persona\\bin\\persona-link-service.exe</Command></Task>\n"
	if err := writeUTF16(path, s); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	if b[0] != 0xff || b[1] != 0xfe {
		t.Fatalf("no byte order mark: % x", b[:2])
	}
	if got, err := readUTF16(path); err != nil || got != s {
		t.Fatalf("%q %v", got, err)
	}
}

func TestInstallOnWindows(t *testing.T) {
	f, registered := newWindowsEnv(t)
	f.pairHere(t)
	node := filepath.Join(t.TempDir(), "personad.exe")
	if err := os.WriteFile(node, []byte("node build"), 0o755); err != nil {
		t.Fatal(err)
	}
	answer := f.onCommand
	f.onCommand = func(call string) (string, error) {
		if strings.HasPrefix(call, "schtasks /Run") {
			f.saveStatus(t, link.Status{State: "connected", Kind: "lan", Address: "https://192.0.2.10:18662", Node: "online", HubName: "家里"}, 42)
		}
		return answer(call)
	}
	if err := install(f.env, []string{"--personad", node}); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if !*registered {
		t.Fatal("task not registered")
	}
	bin := filepath.Join(f.home, ".persona", "bin")
	if f.binPath() != filepath.Join(bin, "persona-link.exe") || f.nodeBin() != filepath.Join(bin, "personad.exe") {
		t.Fatal(f.binPath(), f.nodeBin())
	}
	if b, _ := os.ReadFile(f.nodeBin()); string(b) != "node build" {
		t.Fatalf("node %q", b)
	}
	if b, _ := os.ReadFile(f.serviceExePath()); subsystemOf(t, b) != peSubsystemGUI {
		t.Fatal("the service's copy is not console-less")
	}
	x, err := readUTF16(f.taskFile())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<Command>" + f.serviceExePath() + "</Command>", "<Arguments>supervise</Arguments>", `<UserId>PC\me &amp; co</UserId>`} {
		if !strings.Contains(x, want) {
			t.Errorf("task lacks %s", want)
		}
	}
	want := []string{"schtasks /Query /TN Persona Link /FO CSV /NH", "schtasks /Create /TN Persona Link /XML " + f.taskFile() + " /F",
		"schtasks /Run /TN Persona Link"}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ran %q", f.calls)
	}
	out := f.out.String()
	for _, want := range []string{"装好了 " + f.binPath(), "装好了 " + f.nodeBin(), "装好了计划任务「Persona Link」",
		"常驻 node 和 persona-link退出了几秒内重启", "连上了：「家里」"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if !nodeStatus(f.env).Installed {
		t.Error("node status says the node is not in the task")
	}
	exe := f.serviceExePath()
	if got, want := strings.Join(f.trayCalls, "\n"), strings.Join([]string{"quit", "autostart " + exe, "links " + exe, "start " + exe}, "\n"); got != want {
		t.Errorf("tray:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(out, "托盘图标已启动") {
		t.Errorf("output lacks the tray:\n%s", out)
	}

	// Again, as an upgrade: the running task is ended first (its programs cannot be replaced while they run), and
	// install waits for the old persona-link to let go of the run lock.
	release, err := link.LockRun(f.configPath())
	if err != nil {
		t.Fatal(err)
	}
	f.calls, f.trayCalls = nil, nil
	f.out.Reset()
	f.onCommand = func(call string) (string, error) {
		switch {
		case strings.HasPrefix(call, "schtasks /End"):
			release()
		case strings.HasPrefix(call, "schtasks /Run"):
			f.saveStatus(t, link.Status{State: "connected", Node: "online"}, 43)
		}
		return answer(call)
	}
	if err := install(f.env, []string{"--no-node"}); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if len(f.calls) < 2 || f.calls[1] != "schtasks /End /TN Persona Link" {
		t.Fatalf("ran %q", f.calls)
	}
	if strings.Contains(f.out.String(), "还有一个 persona-link 在运行") {
		t.Fatalf("output:\n%s", f.out)
	}
	if x, _ := readUTF16(f.taskFile()); !strings.Contains(x, "<Arguments>supervise --no-node</Arguments>") {
		t.Fatal("--no-node not in the task")
	}
	if nodeStatus(f.env).Installed {
		t.Error("node status says the node is in the task")
	}
	if len(f.trayCalls) == 0 || f.trayCalls[0] != "quit" || f.trayCalls[len(f.trayCalls)-1] != "start "+exe {
		t.Errorf("tray on upgrade: %q", f.trayCalls)
	}
}

func TestInstallOnWindowsWithoutTheTray(t *testing.T) {
	f, _ := newWindowsEnv(t)
	f.pairHere(t)
	f.trayAuto = true // an earlier install turned it on
	answer := f.onCommand
	f.onCommand = func(call string) (string, error) {
		if strings.HasPrefix(call, "schtasks /Run") {
			f.saveStatus(t, link.Status{State: "connected", Node: "online"}, 42)
		}
		return answer(call)
	}
	if err := install(f.env, []string{"--no-node", "--no-tray"}); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if got := strings.Join(f.trayCalls, ","); got != "quit,autostart off" {
		t.Errorf("tray: %q", f.trayCalls)
	}
	if f.trayAuto || f.trayUp {
		t.Error("the tray still starts at sign-in, or runs")
	}
	if out := f.out.String(); !strings.Contains(out, "托盘图标：不装（--no-tray）") {
		t.Errorf("output:\n%s", out)
	}
}

func TestInstallOnWindowsWithoutTheNode(t *testing.T) {
	f, _ := newWindowsEnv(t)
	err := install(f.env, nil)
	if x, _ := readUTF16(f.taskFile()); !strings.Contains(x, "<Arguments>supervise --no-node</Arguments>") {
		t.Fatalf("task %s (%v)", x, err)
	}
	out := f.out.String()
	for _, want := range []string{"常驻 node 没装好：没有 " + f.nodeBin(), "--personad", "还没配对"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestUninstallOnWindows(t *testing.T) {
	f, registered := newWindowsEnv(t)
	if err := install(f.env, nil); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.calls, f.trayCalls = nil, nil
	f.out.Reset()
	if err := uninstall(f.env, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.trayCalls, ","); got != "quit,autostart off,unlinks,data" {
		t.Errorf("tray: %q", f.trayCalls)
	}
	if *registered || fileExists(f.taskFile()) || fileExists(f.serviceExePath()) {
		t.Fatalf("left behind: registered %v, %v, %v", *registered, fileExists(f.taskFile()), fileExists(f.serviceExePath()))
	}
	want := []string{"schtasks /Query /TN Persona Link /FO CSV /NH", "schtasks /Query /TN Persona Link /FO CSV /NH",
		"schtasks /End /TN Persona Link", "schtasks /Delete /TN Persona Link /F"}
	if strings.Join(f.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("ran %q", f.calls)
	}
	if out := f.out.String(); !strings.Contains(out, "停掉并删掉了计划任务「Persona Link」") {
		t.Fatalf("output:\n%s", out)
	}
	f.out.Reset()
	if err := uninstall(f.env, nil); err != nil || !strings.Contains(f.out.String(), "没装计划任务") {
		t.Fatalf("%v\n%s", err, f.out)
	}
}

func TestStatusAndNodeOnWindows(t *testing.T) {
	f, registered := newWindowsEnv(t)
	r := gather(f.env)
	var out strings.Builder
	r.serviceText(func(format string, a ...any) { fmt.Fprintf(&out, format+"\n", a...) }, "me")
	if r.Service == nil || r.Service.Manager != "schtasks" || !strings.Contains(out.String(), "没装") {
		t.Fatalf("%+v %q", r.Service, out.String())
	}
	if err := writeUTF16(f.taskFile(), taskXML(f.user, f.serviceExePath(), "supervise", f.now())); err != nil {
		t.Fatal(err)
	}
	*registered = true
	if s := gather(f.env).Service; !s.Installed || s.Active != "Running" {
		t.Fatalf("%+v", s)
	}
	if tr := r.Tray; tr == nil || tr.Running || tr.Autostart || !strings.Contains(r.text(f.now(), "me"), "托盘图标：没在运行") {
		t.Fatalf("tray before: %+v\n%s", tr, r.text(f.now(), "me"))
	}
	f.trayUp, f.trayAuto = true, true
	if r := gather(f.env); !r.Tray.Running || !r.Tray.Autostart || !strings.Contains(r.text(f.now(), "me"), "托盘图标：在运行 · 登录时启动") {
		t.Fatalf("tray after: %+v\n%s", r.Tray, r.text(f.now(), "me"))
	}
	if st := nodeStatus(f.env); !st.Installed || st.Running != "Running" {
		t.Fatalf("%+v", st)
	}
	for _, sub := range []string{"install", "uninstall"} {
		if err := nodeCmd(f.env, []string{sub}); err == nil || !strings.Contains(err.Error(), "同一个计划任务") {
			t.Errorf("node %s: %v", sub, err)
		}
	}
}

// A "Persona Link" task installed from another data directory answers schtasks under the same name; status here must
// not take it for its own background service, and the text has to agree with status --json (#23171).
func TestStatusOnWindowsWithAnotherDataDirectorysTask(t *testing.T) {
	f, registered := newWindowsEnv(t)
	other := filepath.Join(t.TempDir(), ".persona")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeUTF16(filepath.Join(other, "persona-link-task.xml"), taskXML(f.user, filepath.Join(other, "bin", serviceExe), "supervise", f.now())); err != nil {
		t.Fatal(err)
	}
	*registered = true

	statusOf := func() (installed bool, text string) {
		t.Helper()
		f.out.Reset()
		if err := status(f.env, []string{"--json"}); err != nil && codeOf(err) != 1 {
			t.Fatal(err)
		}
		var r struct {
			Service *serviceState `json:"service"`
		}
		if err := json.Unmarshal(f.out.Bytes(), &r); err != nil || r.Service == nil {
			t.Fatalf("%v: %s", err, f.out)
		}
		f.out.Reset()
		_ = status(f.env, nil)
		return r.Service.Installed, f.out.String()
	}

	installed, text := statusOf()
	if installed || strings.Contains(text, "登录时启动") || !strings.Contains(text, "后台服务：没装") || !strings.Contains(text, "不是这个数据目录（") {
		t.Fatalf("another data directory's task: installed = %v\n%s", installed, text)
	}

	if err := writeUTF16(f.taskFile(), taskXML(f.user, f.serviceExePath(), "supervise", f.now())); err != nil {
		t.Fatal(err)
	}
	installed, text = statusOf()
	if !installed || !strings.Contains(text, "后台服务：计划任务「Persona Link」· Running · 登录时启动") || strings.Contains(text, "不是这个数据目录（") {
		t.Fatalf("this data directory's task: installed = %v\n%s", installed, text)
	}
}

func TestInstallOnWindowsIgnoresPersonaNodeBinary(t *testing.T) {
	f, _ := newWindowsEnv(t)
	f.pairHere(t)

	if err := os.MkdirAll(filepath.Dir(f.personaNodeBin()), 0o755); err != nil {
		t.Fatal(err)
	}
	const personaNodeBytes = "persona-node build"
	if err := os.WriteFile(f.personaNodeBin(), []byte(personaNodeBytes), 0o755); err != nil {
		t.Fatal(err)
	}

	node := filepath.Join(t.TempDir(), "personad.exe")
	const personadBytes = "personad build"
	if err := os.WriteFile(node, []byte(personadBytes), 0o755); err != nil {
		t.Fatal(err)
	}

	answer := f.onCommand
	f.onCommand = func(call string) (string, error) {
		switch {
		case call == f.personaNodeBin()+" node-update-check":
			b, err := os.ReadFile(f.personaNodeBin())
			if err != nil {
				return "", err
			}
			if string(b) == personaNodeBytes {
				return `{"program":"persona-node"}`, nil
			}
			return `{"program":"personad"}`, nil
		case strings.HasPrefix(call, "schtasks /Run"):
			f.saveStatus(t, link.Status{State: "connected", Kind: "lan", Address: "https://192.0.2.10:18662", Node: "online"}, 42)
		}
		return answer(call)
	}

	if got := f.nodeBin(); got != f.personadBin() {
		t.Errorf("nodeBin() = %q, want %q", got, f.personadBin())
	}
	if err := install(f.env, []string{"--personad", node}); err != nil {
		t.Fatalf("install: %v\n%s", err, f.out)
	}
	if got, err := os.ReadFile(f.personadBin()); err != nil || string(got) != personadBytes {
		t.Fatalf("personad.exe = %q (%v), want %q", got, err, personadBytes)
	}
	if got, err := os.ReadFile(f.personaNodeBin()); err != nil || string(got) != personaNodeBytes {
		t.Fatalf("persona-node.exe was modified: %q (%v), want %q", got, err, personaNodeBytes)
	}
	st := nodeStatus(f.env)
	if st.Bin != f.personadBin() || !st.HasBin {
		t.Fatalf("nodeStatus() = %+v, want Bin=%q HasBin=true", st, f.personadBin())
	}
}

func TestInstallOnWindowsRollsBackTaskOnFailure(t *testing.T) {
	t.Run("fresh install create fails removes task file", func(t *testing.T) {
		f, registered := newWindowsEnv(t)
		node := filepath.Join(t.TempDir(), "personad.exe")
		if err := os.WriteFile(node, []byte("node build"), 0o755); err != nil {
			t.Fatal(err)
		}
		answer := f.onCommand
		f.onCommand = func(call string) (string, error) {
			if strings.HasPrefix(call, "schtasks /Create") {
				return "ERROR: Access is denied.", errors.New("exit status 1")
			}
			return answer(call)
		}
		if err := install(f.env, []string{"--personad", node}); err == nil {
			t.Fatal("expected install to fail when schtasks /Create fails")
		}
		if *registered {
			t.Fatal("task should not be registered after failed /Create")
		}
		if fileExists(f.taskFile()) {
			t.Fatalf("orphaned task XML left behind at %s", f.taskFile())
		}
		if s := gather(f.env).Service; s.Installed {
			t.Fatalf("status reports Installed=true after failed /Create: %+v", s)
		}
		if st := nodeStatus(f.env); st.Installed {
			t.Fatalf("nodeStatus reports Installed=true after failed /Create: %+v", st)
		}
	})

	t.Run("fresh install run fails deletes task and removes task file", func(t *testing.T) {
		f, registered := newWindowsEnv(t)
		node := filepath.Join(t.TempDir(), "personad.exe")
		if err := os.WriteFile(node, []byte("node build"), 0o755); err != nil {
			t.Fatal(err)
		}
		answer := f.onCommand
		f.onCommand = func(call string) (string, error) {
			if strings.HasPrefix(call, "schtasks /Run") {
				return "ERROR: The task could not be started.", errors.New("exit status 1")
			}
			return answer(call)
		}
		if err := install(f.env, []string{"--personad", node}); err == nil {
			t.Fatal("expected install to fail when schtasks /Run fails")
		}
		if *registered {
			t.Fatal("newly created task should be deleted after failed /Run")
		}
		if fileExists(f.taskFile()) {
			t.Fatalf("orphaned task XML left behind at %s", f.taskFile())
		}
		if s := gather(f.env).Service; s.Installed {
			t.Fatalf("status reports Installed=true after failed /Run: %+v", s)
		}
		if st := nodeStatus(f.env); st.Installed {
			t.Fatalf("nodeStatus reports Installed=true after failed /Run: %+v", st)
		}
	})

	t.Run("reinstall create fails restores previous task file", func(t *testing.T) {
		f, registered := newWindowsEnv(t)
		prevXML := taskXML(f.user, f.serviceExePath(), "supervise", f.now().Add(-time.Hour))
		if err := writeUTF16(f.taskFile(), prevXML); err != nil {
			t.Fatal(err)
		}
		prevBytes, err := os.ReadFile(f.taskFile())
		if err != nil {
			t.Fatal(err)
		}
		*registered = true
		answer := f.onCommand
		f.onCommand = func(call string) (string, error) {
			if strings.HasPrefix(call, "schtasks /Create") {
				return "ERROR: Access is denied.", errors.New("exit status 1")
			}
			return answer(call)
		}
		if err := install(f.env, []string{"--no-node"}); err == nil {
			t.Fatal("expected reinstall to fail when schtasks /Create fails")
		}
		if !*registered {
			t.Fatal("prior task should stay registered after failed reinstall /Create")
		}
		gotBytes, err := os.ReadFile(f.taskFile())
		if err != nil {
			t.Fatalf("task XML missing after failed reinstall: %v", err)
		}
		if string(gotBytes) != string(prevBytes) {
			t.Fatalf("task XML was not restored after failed reinstall /Create")
		}
		if !nodeStatus(f.env).Installed {
			t.Fatal("nodeStatus lost prior supervise config after failed reinstall /Create")
		}
	})

	t.Run("reinstall run fails restores and re-registers previous task file", func(t *testing.T) {
		f, registered := newWindowsEnv(t)
		prevXML := taskXML(f.user, f.serviceExePath(), "supervise", f.now().Add(-time.Hour))
		if err := writeUTF16(f.taskFile(), prevXML); err != nil {
			t.Fatal(err)
		}
		prevBytes, err := os.ReadFile(f.taskFile())
		if err != nil {
			t.Fatal(err)
		}
		*registered = true
		var createdXMLs []string
		answer := f.onCommand
		f.onCommand = func(call string) (string, error) {
			switch {
			case strings.HasPrefix(call, "schtasks /Create"):
				x, rerr := readUTF16(f.taskFile())
				if rerr != nil {
					t.Fatalf("read task XML during /Create: %v", rerr)
				}
				createdXMLs = append(createdXMLs, x)
			case strings.HasPrefix(call, "schtasks /Run"):
				return "ERROR: The task could not be started.", errors.New("exit status 1")
			}
			return answer(call)
		}
		if err := install(f.env, []string{"--no-node"}); err == nil {
			t.Fatal("expected reinstall to fail when schtasks /Run fails")
		}
		if !*registered {
			t.Fatal("prior task should stay registered after failed reinstall /Run")
		}
		gotBytes, err := os.ReadFile(f.taskFile())
		if err != nil {
			t.Fatalf("task XML missing after failed reinstall /Run: %v", err)
		}
		if string(gotBytes) != string(prevBytes) {
			t.Fatalf("task XML was not restored after failed reinstall /Run")
		}
		if len(createdXMLs) != 2 || createdXMLs[1] != prevXML {
			t.Fatalf("expected second schtasks /Create to re-register prior XML; got %d create call(s)", len(createdXMLs))
		}
		if !nodeStatus(f.env).Installed {
			t.Fatal("nodeStatus lost prior supervise config after failed reinstall /Run")
		}
	})
}
