package osproc

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestRunnerCommandWindows(t *testing.T) {
	cmd := RunnerCommand("runner.exe", []string{"space argument", "--flag"}, "runner")
	if !reflect.DeepEqual(cmd.Args, []string{"runner.exe", "space argument", "--flag"}) {
		t.Fatalf("args: %q", cmd.Args)
	}
	want := uint32(windows.CREATE_BREAKAWAY_FROM_JOB | windows.DETACHED_PROCESS | windows.CREATE_NO_WINDOW)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags != want {
		t.Fatalf("attributes: %+v", cmd.SysProcAttr)
	}
}

func TestStartRunnerCommandRefusesMissingBreakawayFlag(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=TestRunnerBreakawayHelper")
	if err := StartRunnerCommand(cmd); !errors.Is(err, ErrBreakawayNotAllowed) {
		t.Fatalf("StartRunnerCommand without CREATE_BREAKAWAY_FROM_JOB = %v, want ErrBreakawayNotAllowed", err)
	}
}

type breakawayProbeReport struct {
	InJob       bool   `json:"in_job"`
	LimitFlags  uint32 `json:"limit_flags"`
	CheckErr    string `json:"check_err,omitempty"`
	CheckDenied bool   `json:"check_denied"`
	StartErr    string `json:"start_err,omitempty"`
	StartDenied bool   `json:"start_denied"`
	ChildPID    int    `json:"child_pid"`
}

// TestRunnerBreakawayHelper is invoked as a subprocess by TestRunnerBreakawayFailClosedAndNestedSurvival.
func TestRunnerBreakawayHelper(t *testing.T) {
	switch os.Getenv("OSPROC_BREAKAWAY_HELPER") {
	case "child":
		select {}
	case "probe":
		// Wait until the parent assigns this process to its isolated test Job Object.
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		var rep breakawayProbeReport
		inJob, flags, qErr := CurrentJobLimitFlags()
		rep.InJob = inJob
		rep.LimitFlags = flags
		if qErr != nil {
			rep.CheckErr = qErr.Error()
		}
		if err := CheckRunnerBreakaway(); err != nil {
			rep.CheckErr = err.Error()
			rep.CheckDenied = errors.Is(err, ErrBreakawayNotAllowed) && errors.Is(err, windows.ERROR_ACCESS_DENIED)
		}
		child := RunnerCommand(os.Args[0], []string{"-test.run=TestRunnerBreakawayHelper"}, "breakaway-probe-child")
		child.Env = append(os.Environ(), "OSPROC_BREAKAWAY_HELPER=child")
		if err := StartRunnerCommand(child); err != nil {
			rep.StartErr = err.Error()
			rep.StartDenied = errors.Is(err, windows.ERROR_ACCESS_DENIED)
		} else {
			rep.ChildPID = child.Process.Pid
		}
		data, _ := json.Marshal(rep)
		fmt.Println(string(data))
		// Stay alive until the parent closes the Job Object handle.
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
}

// TestRunnerBreakawayFailClosedAndNestedSurvival mirrors the Windows preflight cases:
//   - 0x2000 (KILL_ON_JOB_CLOSE only): CheckRunnerBreakaway and StartRunnerCommand both fail closed with ACCESS_DENIED.
//   - 0x2800 (KILL_ON_JOB_CLOSE | BREAKAWAY_OK): breakaway succeeds even inside an enclosing outer Job, and the
//     broken-away child survives when the inner Job closes and terminates the helper.
func TestRunnerBreakawayFailClosedAndNestedSurvival(t *testing.T) {
	runCase := func(t *testing.T, limitFlags uint32) (breakawayProbeReport, windows.Handle, *exec.Cmd, io.Closer) {
		t.Helper()
		job, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatalf("CreateJobObject: %v", err)
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: limitFlags},
		}
		if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			windows.CloseHandle(job)
			t.Fatalf("SetInformationJobObject(0x%08x): %v", limitFlags, err)
		}

		cmd := exec.Command(os.Args[0], "-test.run=TestRunnerBreakawayHelper")
		cmd.Env = append(os.Environ(), "OSPROC_BREAKAWAY_HELPER=probe")
		stdin, err := cmd.StdinPipe()
		if err != nil {
			windows.CloseHandle(job)
			t.Fatal(err)
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatal(err)
		}
		procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatal(err)
		}
		assignErr := windows.AssignProcessToJobObject(job, procHandle)
		windows.CloseHandle(procHandle)
		if assignErr != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatalf("AssignProcessToJobObject: %v", assignErr)
		}
		if _, err := io.WriteString(stdin, "go\n"); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatal(err)
		}
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatalf("read probe output: %v", err)
		}
		var rep breakawayProbeReport
		if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &rep); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			stdin.Close()
			windows.CloseHandle(job)
			t.Fatalf("decode probe report %q: %v", line, err)
		}
		return rep, job, cmd, stdin
	}

	t.Run("kill_on_close_only_fails_closed", func(t *testing.T) {
		rep, job, cmd, stdin := runCase(t, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE)
		defer stdin.Close()
		defer func() {
			windows.CloseHandle(job)
			_ = cmd.Wait()
		}()
		if !rep.InJob || rep.LimitFlags != windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE {
			t.Fatalf("report = %+v, want in_job=true limit_flags=0x2000", rep)
		}
		if !rep.CheckDenied {
			t.Fatalf("CheckRunnerBreakaway did not fail closed: %+v", rep)
		}
		if !rep.StartDenied || rep.ChildPID != 0 {
			t.Fatalf("StartRunnerCommand did not fail closed with ERROR_ACCESS_DENIED: %+v", rep)
		}
	})

	t.Run("breakaway_ok_detaches_and_survives_job_close", func(t *testing.T) {
		const wantFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
		rep, job, cmd, stdin := runCase(t, wantFlags)
		defer stdin.Close()
		if !rep.InJob || rep.LimitFlags&wantFlags != wantFlags {
			windows.CloseHandle(job)
			_ = cmd.Wait()
			t.Fatalf("report = %+v, want limit_flags containing 0x%08x", rep, wantFlags)
		}
		if rep.CheckErr != "" || rep.StartErr != "" || rep.ChildPID <= 0 {
			windows.CloseHandle(job)
			_ = cmd.Wait()
			t.Fatalf("breakaway failed under 0x2800 job: %+v", rep)
		}

		childHandle, err := windows.OpenProcess(
			windows.SYNCHRONIZE|windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION,
			false,
			uint32(rep.ChildPID),
		)
		if err != nil {
			windows.CloseHandle(job)
			_ = cmd.Wait()
			t.Fatalf("OpenProcess(child %d): %v", rep.ChildPID, err)
		}
		t.Cleanup(func() {
			_ = windows.TerminateProcess(childHandle, 0)
			_ = windows.CloseHandle(childHandle)
		})

		inInnerJob, err := processInJob(childHandle, job)
		if err != nil || inInnerJob {
			windows.CloseHandle(job)
			_ = cmd.Wait()
			t.Fatalf("broken-away child still in inner job: inInnerJob=%v err=%v", inInnerJob, err)
		}

		// Close the inner Job: the helper must die, while the broken-away child survives.
		if err := windows.CloseHandle(job); err != nil {
			t.Fatalf("CloseHandle(job): %v", err)
		}
		_ = cmd.Wait()

		if ev, _ := windows.WaitForSingleObject(childHandle, 0); ev != uint32(windows.WAIT_TIMEOUT) {
			t.Fatal("broken-away child exited when inner job closed")
		}
		var code uint32
		if err := windows.GetExitCodeProcess(childHandle, &code); err != nil || code != 259 {
			t.Fatalf("broken-away child exitCode = %d (err=%v), want 259 (STILL_ACTIVE)", code, err)
		}
	})
}
