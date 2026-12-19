package osproc

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const runnerCreationFlags uint32 = windows.CREATE_BREAKAWAY_FROM_JOB | windows.DETACHED_PROCESS | windows.CREATE_NO_WINDOW

// ErrBreakawayNotAllowed is returned when the enclosing Windows Job Object does not allow
// CREATE_BREAKAWAY_FROM_JOB. Runner and session host launches fail closed rather than silently
// inheriting the supervisor's Job lifetime.
var ErrBreakawayNotAllowed = errors.New("windows job object does not allow breakaway")

var (
	runnerKernel32     = windows.NewLazySystemDLL("kernel32.dll")
	procIsProcessInJob = runnerKernel32.NewProc("IsProcessInJob")
)

// RunnerCommand prepares a runner outside the supervisor's Job and console.
// The enclosing Job must allow explicit breakaway; a failure to break away is
// returned by Start rather than silently retaining the supervisor's lifetime.
func RunnerCommand(binary string, args []string, id string) *exec.Cmd {
	cmd := exec.Command(binary, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: runnerCreationFlags}
	return cmd
}

// CurrentJobLimitFlags reports whether this process is assigned to a Windows Job Object and,
// when it is, returns the enclosing Job's BasicLimitInformation.LimitFlags.
func CurrentJobLimitFlags() (inJob bool, flags uint32, err error) {
	inJob, err = processInJob(windows.CurrentProcess(), 0)
	if err != nil {
		return false, 0, fmt.Errorf("check current process job membership: %w", err)
	}
	if !inJob {
		return false, 0, nil
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if err := windows.QueryInformationJobObject(
		0,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
		nil,
	); err != nil {
		return true, 0, fmt.Errorf("query enclosing job object: %w", err)
	}
	return true, info.BasicLimitInformation.LimitFlags, nil
}

// CheckRunnerBreakaway fails closed when this process runs inside a Windows Job Object whose
// LimitFlags disallow CREATE_BREAKAWAY_FROM_JOB. Callers use it before starting Windows hot
// handover so an outdated supervisor (LimitFlags=0x2000) is detected immediately instead of
// silently degrading to non-detached children.
func CheckRunnerBreakaway() error {
	inJob, flags, err := CurrentJobLimitFlags()
	if err != nil {
		return err
	}
	if !inJob {
		return nil
	}
	const allowMask = windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	if flags&allowMask == 0 {
		return fmt.Errorf("%w: limit_flags=0x%08x (upgrade persona-link-service.exe to enable JOB_OBJECT_LIMIT_BREAKAWAY_OK): %w",
			ErrBreakawayNotAllowed, flags, windows.ERROR_ACCESS_DENIED)
	}
	return nil
}

// StartRunnerCommand starts a command prepared by RunnerCommand and fails closed if breakaway
// flags were stripped or if Windows rejects CREATE_BREAKAWAY_FROM_JOB (ERROR_ACCESS_DENIED).
// It never retries without CREATE_BREAKAWAY_FROM_JOB.
func StartRunnerCommand(cmd *exec.Cmd) error {
	if cmd == nil {
		return errors.New("runner command is nil")
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_BREAKAWAY_FROM_JOB == 0 {
		return fmt.Errorf("%w: command missing CREATE_BREAKAWAY_FROM_JOB", ErrBreakawayNotAllowed)
	}
	err := cmd.Start()
	if err == nil {
		return nil
	}
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		if bErr := CheckRunnerBreakaway(); bErr != nil {
			return fmt.Errorf("%w: start failed: %v", bErr, err)
		}
	}
	return err
}

func processInJob(process, job windows.Handle) (bool, error) {
	var inJob uint32
	r1, _, callErr := procIsProcessInJob.Call(
		uintptr(process),
		uintptr(job),
		uintptr(unsafe.Pointer(&inJob)),
	)
	if r1 == 0 {
		if callErr == nil || callErr == windows.ERROR_SUCCESS {
			return false, errors.New("IsProcessInJob failed")
		}
		return false, callErr
	}
	return inJob != 0, nil
}
