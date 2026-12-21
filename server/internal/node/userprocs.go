package node

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"
)

// procSnapshotTTL is how long one walk of the process table serves later callers. The Claude scan
// (refreshClaudeDirs) and the Codex scan (discoverCodex) each run every 30 s; runCodex starts its scan on the first
// tick after a newer snapshot appears, so in steady state both use one walk per 30 s.
const procSnapshotTTL = 25 * time.Second

// procSnapshot is the last walk of this user's processes (Linux and macOS; see userProcesses).
var procSnapshot struct {
	sync.Mutex
	at       time.Time
	argv     map[int][]string
	complete bool
}

// userProcesses maps pid -> argv for every process of the node's own user. The map is shared between callers:
// read it, do not modify it. Linux walks /proc for this, macOS its process table (userprocs_darwin.go); elsewhere it
// is empty (Windows reads its process table per scan).
func userProcesses() map[int][]string {
	argv, _ := userProcessesChecked()
	return argv
}

// userProcessesChecked is userProcesses and whether the walk read every process entry and command line of the user.
// Callers that may omit persistent state only on complete knowledge use this; the ordinary session and port scans do
// not need it.
func userProcessesChecked() (map[int][]string, bool) {
	procSnapshot.Lock()
	defer procSnapshot.Unlock()
	if procSnapshot.argv != nil && time.Since(procSnapshot.at) < procSnapshotTTL {
		return procSnapshot.argv, procSnapshot.complete
	}
	procSnapshot.argv, procSnapshot.complete = readProcArgvChecked("/proc", uint32(os.Getuid()))
	procSnapshot.at = time.Now()
	return procSnapshot.argv, procSnapshot.complete
}

// procSnapshotAfter reports whether a still-fresh snapshot was taken after t (always false off Linux and macOS).
func procSnapshotAfter(t time.Time) bool {
	procSnapshot.Lock()
	defer procSnapshot.Unlock()
	return procSnapshot.argv != nil && procSnapshot.at.After(t) && time.Since(procSnapshot.at) < procSnapshotTTL
}

// userProcessArgv is the walk the Claude and Codex scans read: the shared snapshot (userProcessesChecked), or a new
// walk when fresh. ok is false where there is no walk (Windows) or the process table could not be listed (macOS): the
// scan then asks ps, as before.
func userProcessArgv(fresh bool) (procs map[int][]string, complete, ok bool) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		return nil, false, false
	}
	if fresh {
		procs, complete = readProcArgvChecked("/proc", uint32(os.Getuid()))
	} else {
		procs, complete = userProcessesChecked()
	}
	return procs, complete, procs != nil
}

// procargsEnviron is the environment in macOS's KERN_PROCARGS2 data as Linux's /proc/<pid>/environ holds it
// (NAME=value strings, each ending in a NUL): the strings after the executable path and the argc arguments, up to the
// first empty one. The kernel's own strings (executable_file=…, ptr_munge=…) follow after padding and are not the
// environment. Only the Claude and Codex scans read it, for their own processes (readProcEnviron); it is never logged.
func procargsEnviron(data []byte) (string, error) {
	invalid := errors.New("incomplete process arguments")
	if len(data) < 4 {
		return "", invalid
	}
	argc := int(binary.NativeEndian.Uint32(data[:4]))
	if argc < 1 || argc > len(data)-4 {
		return "", invalid
	}
	data = data[4:]
	end := bytes.IndexByte(data, 0)
	if end < 1 {
		return "", invalid
	}
	data = bytes.TrimLeft(data[end:], "\x00")
	for range argc {
		if end = bytes.IndexByte(data, 0); end < 0 {
			return "", invalid
		}
		data = data[end+1:]
	}
	var env strings.Builder
	for {
		end = bytes.IndexByte(data, 0)
		if end <= 0 { // the first empty string, or the end of the data
			return env.String(), nil
		}
		env.Write(data[:end+1])
		data = data[end+1:]
	}
}
