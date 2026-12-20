//go:build windows

package traex_test

import "syscall"

// processQueryLimitedInformation is the Win32 access right 0x1000. It is not
// exported by the stdlib syscall package (which only names the older
// PROCESS_QUERY_INFORMATION); the limited right is sufficient for
// GetExitCodeProcess and works on Windows Vista and newer.
const processQueryLimitedInformation = 0x1000

// processGone reports whether a child process with pid has exited. On Windows
// there is no signal 0: open the process and read its exit code. A process that
// has exited reports a code other than STILL_ACTIVE (259).
func processGone(pid int) bool {
	if pid <= 0 {
		return true
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		// The process is gone (or otherwise unqueryable); the driver's own
		// child is fully reaped by Close in the tests that use this helper.
		return true
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	return code != 259 // STILL_ACTIVE
}
