//go:build unix

package osproc

import (
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const listenFDsStart = 3
const edgeListenFDs = "PERSONA_HUB_EDGE_FDS"

func TakeListenerFiles() ([]*os.File, string) {
	pid, err := strconv.Atoi(os.Getenv("LISTEN_PID"))
	count, _ := strconv.Atoi(os.Getenv("LISTEN_FDS"))
	names := os.Getenv("LISTEN_FDNAMES")
	edgeFDs := os.Getenv(edgeListenFDs)
	for _, key := range []string{"LISTEN_PID", "LISTEN_FDS", "LISTEN_FDNAMES", edgeListenFDs} {
		_ = os.Unsetenv(key)
	}
	if err != nil || pid != os.Getpid() {
		return nil, ""
	}
	var files []*os.File
	take := func(fd int) {
		syscall.CloseOnExec(fd)
		files = append(files, os.NewFile(uintptr(fd), "listen-fd-"+strconv.Itoa(fd)))
	}
	if edgeFDs != "" {
		for number := range strings.SplitSeq(edgeFDs, ",") {
			if fd, err := strconv.Atoi(number); err == nil && fd >= listenFDsStart {
				take(fd)
			}
		}
	} else {
		for fd := listenFDsStart; fd < listenFDsStart+count; fd++ {
			take(fd)
		}
	}
	return files, names
}

func ExecKeepingListeners(path string, argv, env []string, sockets []*os.File, names string) error {
	defer runtime.KeepAlive(sockets)
	var fds []int
	for _, socket := range sockets {
		raw, err := socket.SyscallConn()
		if err != nil {
			return err
		}
		if err := raw.Control(func(fd uintptr) { fds = append(fds, int(fd)) }); err != nil {
			return err
		}
	}
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	for _, fd := range fds {
		if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_SETFD, 0); errno != 0 {
			return errno
		}
		defer syscall.CloseOnExec(fd)
	}
	return syscall.Exec(path, argv, append(env, execListenEnv(fds, names)...))
}

func execListenEnv(fds []int, names string) []string {
	if len(fds) == 0 {
		return nil
	}
	env := []string{"LISTEN_PID=" + strconv.Itoa(os.Getpid())}
	for index, fd := range fds {
		if fd != listenFDsStart+index {
			var numbers []string
			for _, number := range fds {
				numbers = append(numbers, strconv.Itoa(number))
			}
			return append(env, edgeListenFDs+"="+strings.Join(numbers, ","))
		}
	}
	env = append(env, "LISTEN_FDS="+strconv.Itoa(len(fds)))
	if names != "" {
		env = append(env, "LISTEN_FDNAMES="+names)
	}
	return env
}
