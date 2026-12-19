// Command launcher is the Windows program of a fake tool for tests (internal/testkit/fakeexe): <name>.exe runs
// <name>.fake, whose first line is #! and the Windows command that runs it, with the arguments this program got. It is
// LAUNCHER_SOURCE of scripts/test/fake_exe.py in Go, built by fakeexe with the go tool the tests run under.
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

const (
	extendedLimitInformation = 9      // JobObjectExtendedLimitInformation
	killOnJobClose           = 0x2000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	createSuspended          = 0x4    // CREATE_SUSPENDED
)

// jobLimits is JOBOBJECT_EXTENDED_LIMIT_INFORMATION.
type jobLimits struct {
	perProcessUserTimeLimit, perJobUserTimeLimit int64
	limitFlags                                   uint32
	minimumWorkingSetSize, maximumWorkingSetSize uintptr
	activeProcessLimit                           uint32
	affinity                                     uintptr
	priorityClass, schedulingClass               uint32
	ioCounters                                   [6]uint64
	processMemoryLimit, jobMemoryLimit           uintptr
	peakProcessMemoryUsed, peakJobMemoryUsed     uintptr
}

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	createJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	setInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	resumeThread             = kernel32.NewProc("ResumeThread")
)

func main() { os.Exit(run()) }

func run() int {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake tool: cannot find this program:", err)
		return 127
	}
	script := strings.TrimSuffix(exe, filepath.Ext(exe)) + ".fake"
	first, err := firstLine(script)
	if err != nil {
		fmt.Fprintf(os.Stderr, "fake tool: cannot read %s: %v\n", script, err)
		return 127
	}
	if !strings.HasPrefix(first, "#!") {
		fmt.Fprintf(os.Stderr, "fake tool: %s does not start with #! and the command that runs it\n", script)
		return 127
	}
	// The command, the script's path (with / so that sh's dirname "$0" works), then each argument quoted again: as
	// given, an unquoted * or a \" outside quotes would be globbed or split by Git Bash's own parsing.
	command := []string{strings.TrimSpace(first[2:]), quote(filepath.ToSlash(script))}
	for _, arg := range os.Args[1:] {
		command = append(command, quote(arg))
	}
	line, err := syscall.UTF16PtrFromString(strings.Join(command, " "))
	if err != nil {
		fmt.Fprintln(os.Stderr, "fake tool:", err)
		return 127
	}
	startup := &syscall.StartupInfo{Flags: syscall.STARTF_USESTDHANDLES}
	startup.Cb = uint32(unsafe.Sizeof(*startup))
	for _, std := range []struct {
		which  int
		handle *syscall.Handle
	}{{syscall.STD_INPUT_HANDLE, &startup.StdInput}, {syscall.STD_OUTPUT_HANDLE, &startup.StdOutput}, {syscall.STD_ERROR_HANDLE, &startup.StdErr}} {
		h, err := syscall.GetStdHandle(std.which)
		if err != nil || h == syscall.InvalidHandle || h == 0 {
			continue
		}
		_ = syscall.SetHandleInformation(h, syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT)
		*std.handle = h
	}
	// The script's processes go into a job that ends them when this program's handle to it closes: when it is killed.
	job, _, _ := createJobObjectW.Call(0, 0)
	limits := jobLimits{limitFlags: killOnJobClose}
	contained := job != 0 && setLimits(job, &limits)
	var child syscall.ProcessInformation
	if err := syscall.CreateProcess(nil, line, nil, nil, true, createSuspended, nil, nil, startup, &child); err != nil {
		fmt.Fprintf(os.Stderr, "fake tool: cannot start %s: %v\n", strings.Join(command, " "), err)
		return 127
	}
	if contained {
		_, _, _ = assignProcessToJobObject.Call(job, uintptr(child.Process))
	}
	_, _, _ = resumeThread.Call(uintptr(child.Thread))
	_, _ = syscall.WaitForSingleObject(child.Process, syscall.INFINITE)
	var code uint32
	if err := syscall.GetExitCodeProcess(child.Process, &code); err != nil {
		code = 127
	}
	if contained {
		// Ended on its own: whatever it left running in the background keeps running, as it would on Linux.
		limits.limitFlags = 0
		setLimits(job, &limits)
	}
	return int(code)
}

func setLimits(job uintptr, limits *jobLimits) bool {
	ok, _, _ := setInformationJobObject.Call(job, extendedLimitInformation, uintptr(unsafe.Pointer(limits)), unsafe.Sizeof(*limits))
	return ok != 0
}

func firstLine(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	line, err := bufio.NewReader(f).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// quote puts one argument in double quotes, backslashes doubled before a quote and at the end: read back the same by
// the C runtime and by Git Bash.
func quote(arg string) string {
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, c := range arg {
		if c == '\\' {
			backslashes++
			continue
		}
		if c == '"' {
			backslashes = backslashes*2 + 1
		}
		b.WriteString(strings.Repeat(`\`, backslashes))
		b.WriteRune(c)
		backslashes = 0
	}
	b.WriteString(strings.Repeat(`\`, backslashes*2))
	b.WriteByte('"')
	return b.String()
}
