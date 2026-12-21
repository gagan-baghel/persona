//go:build unix

package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/osproc"
)

// This descriptor ticket is valid only in the same PID after exec, and is consumed before starting any child.
const residentHandoverEnv = "PERSONA_NODE_HANDOVER"

// The optional ticket is separate from the three-field attach ticket. Its two
// slots are node.sock and runtime.sock. A slot is fd,device,inode, 0 when
// omitted, or a bare fd when the replacement only supports the legacy format.
const residentSocketsEnv = "PERSONA_NODE_HANDOVER_SOCKETS"

const ResidentHandoverSupported = true

// SpawnHandoverSupported: Unix hands sessions over in place at the exec (ResidentHandoverSupported), never through a
// supervisor's restart of a new process.
const SpawnHandoverSupported = false

// SocketHandoverSupported: this image takes node.sock and runtime.sock through an exec (residentSocketsEnv).
const SocketHandoverSupported = true

type socketIdentity struct {
	device, inode uint64
}

func bindingIdentity(fi os.FileInfo) socketIdentity {
	s := fi.Sys().(*syscall.Stat_t)
	return socketIdentity{device: uint64(s.Dev), inode: uint64(s.Ino)}
}

type preparedSocket struct {
	file     *os.File
	binding  *socketBinding
	identity socketIdentity
}

type ResidentFiles struct {
	listener, lock *os.File
	attachPath     string
	attachBinding  *socketBinding
	owner          *socketOwner
	withIdentity   bool
	sockets        [2]preparedSocket
}

func (c LocalConfig) handedPaths() [2]string { return [2]string{c.HookPath, c.RuntimePath} }

// Optional slots are read only after the attach listener and run lock have
// been validated. An unverifiable slot gets closed and recovered under that lock.
func (t *ResidentTransport) inheritedSockets(ticket string, attachFD, lockFD int) {
	parts := strings.Split(ticket, ":")
	if len(parts) != 3 || parts[0] != strconv.Itoa(os.Getpid()) {
		return
	}
	paths := t.config.handedPaths()
	used := map[int]bool{attachFD: true, lockFD: true}
	for i, field := range parts[1:] {
		fdField, identity, _ := strings.Cut(field, ",")
		fd, err := strconv.Atoi(fdField)
		if err != nil || fd <= 2 || used[fd] {
			continue
		}
		used[fd] = true
		f := os.NewFile(uintptr(fd), "kept-socket")
		if f == nil {
			continue
		}
		err = t.sockets.adoptSocket(paths[i], f, identity)
		_ = f.Close()
		if err != nil {
			fmt.Fprintf(os.Stderr, "node: handed-over %s not adopted: %v\n", paths[i], err)
		}
	}
}

func (o *socketOwner) adoptSocket(path string, f *os.File, identity string) error {
	dev, inode, _ := strings.Cut(identity, ",")
	deviceID, devErr := strconv.ParseUint(dev, 10, 64)
	inodeID, inoErr := strconv.ParseUint(inode, 10, 64)
	if devErr != nil || inoErr != nil {
		return errors.New("missing or invalid binding identity")
	}
	ln, err := osproc.FileListener(f)
	if err != nil {
		return err
	}
	ul, ok := ln.(*osproc.UnixListener)
	if !ok || ul.Addr().String() != path {
		_ = ln.Close()
		return errors.New("listener is for another path")
	}
	ul.SetUnlinkOnClose(false)
	fi, err := socketEntry(path)
	if err != nil {
		_ = ul.Close()
		return err
	}
	if fi == nil || bindingIdentity(fi) != (socketIdentity{device: deviceID, inode: inodeID}) {
		_ = ul.Close()
		return errors.New("socket path no longer names the handed-over binding")
	}
	o.installLocked(&socketBinding{path: path, ln: ul, boundFileInfo: fi})
	return nil
}

// The three-field ticket cannot identify the socket at the attach path.
// Probe the path before recording its directory entry as the inherited binding.
func inheritedResidentTransport(config LocalConfig) (*ResidentTransport, bool, error) {
	path := config.AttachPath
	ticket := os.Getenv(residentHandoverEnv)
	_ = os.Unsetenv(residentHandoverEnv)
	sockets := os.Getenv(residentSocketsEnv)
	_ = os.Unsetenv(residentSocketsEnv)
	if ticket == "" {
		return nil, false, nil
	}
	parts := strings.Split(ticket, ":")
	invalid := func() (*ResidentTransport, bool, error) {
		return nil, true, fmt.Errorf("invalid resident listener handover")
	}
	if len(parts) != 3 {
		return invalid()
	}
	pid, e1 := strconv.Atoi(parts[0])
	listenerFD, e2 := strconv.Atoi(parts[1])
	lockFD, e3 := strconv.Atoi(parts[2])
	if e1 != nil || e2 != nil || e3 != nil || pid != os.Getpid() || listenerFD <= 2 || lockFD <= 2 || listenerFD == lockFD {
		return invalid()
	}
	listener := os.NewFile(uintptr(listenerFD), "resident-listener")
	lock := os.NewFile(uintptr(lockFD), "resident-lock")
	if listener == nil || lock == nil {
		return invalid()
	}
	defer listener.Close()
	ln, err := osproc.FileListener(listener)
	if err != nil {
		_ = lock.Close()
		return invalid()
	}
	file, statErr := lock.Stat()
	at, pathErr := os.Stat(path + ".run")
	ul, ok := ln.(*osproc.UnixListener)
	if !ok || ul.Addr().String() != path || statErr != nil || pathErr != nil || !os.SameFile(file, at) || !file.Mode().IsRegular() {
		_ = ln.Close()
		_ = lock.Close()
		return invalid()
	}
	if err := unix.Flock(lockFD, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = ln.Close()
		_ = lock.Close()
		return invalid()
	}
	// SealInherited normally did this already. Keep it explicit for direct callers and tests.
	syscall.CloseOnExec(lockFD)
	ul.SetUnlinkOnClose(false)
	binding, err := socketEntry(path)
	if err != nil || binding == nil {
		_ = ul.Close()
		_ = lock.Close()
		return invalid()
	}
	conn, probeErr := net.DialTimeout("unix", path, socketProbeWait)
	if probeErr == nil {
		_ = conn.Close()
	}
	refused := connectionRefused(probeErr)
	if refused {
		binding = nil
	}
	t := newResidentTransport(config, lock)
	o := t.sockets
	if err := o.write(context.Background(), socketLockWait, func() error {
		o.installLocked(&socketBinding{path: path, ln: ul, boundFileInfo: binding})
		t.inheritedSockets(sockets, listenerFD, lockFD)
		if refused {
			if _, err := o.repairAttachLocked(path, "after handover"); err != nil {
				// Keep the inherited listener while the watchdog retries the path.
				fmt.Fprintf(os.Stderr, "node: %v\n", err)
			}
		}
		return nil
	}); err != nil {
		t.Close()
		return nil, true, err
	}
	return t, true, nil
}

func (o *socketOwner) repairAttachLocked(path, stage string) (*socketBinding, error) {
	attachEndpoint := o.endpoints[path]
	attachBinding := attachEndpoint.binding
	if attachBinding != nil && attachBinding.matchesPath() {
		return attachBinding, nil
	}
	repairCtx, cancel := context.WithTimeout(context.Background(), socketLockWait)
	reason, err := o.listenReasonLocked(repairCtx, path, false, nil)
	cancel()
	if err != nil {
		return nil, fmt.Errorf("repair attach socket %s %s: %w", path, stage, err)
	}
	if reason != "" {
		o.logfLocked("socket %s %s, re-creating", path, reason)
		o.logfLocked("listening on %s", path)
	}
	return attachEndpoint.binding, nil
}

// PrepareExec duplicates the attach listener and run lock, and each requested
// kept listener whose binding still matches the path. The write gate holds the
// same listener generation through the identity check and descriptor copy.
func (t *ResidentTransport) PrepareExec(check nodeupdate.Check) (*ResidentFiles, error) {
	o := t.sockets
	o.mu.Lock()
	defer o.mu.Unlock()
	attachBinding, err := o.repairAttachLocked(t.config.AttachPath, "before exec")
	if err != nil {
		return nil, err
	}
	listener, err := attachBinding.ln.File()
	if err != nil {
		return nil, err
	}
	fd, err := unix.FcntlInt(o.lock.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	files := &ResidentFiles{
		listener:      listener,
		lock:          os.NewFile(uintptr(fd), "resident-lock"),
		attachPath:    t.config.AttachPath,
		attachBinding: attachBinding,
		owner:         o,
		withIdentity:  check.SocketHandoverIdentity,
	}
	if check.SocketHandover {
		for i, path := range t.config.handedPaths() {
			b := o.endpoints[path].binding
			if b == nil || !b.matchesPath() {
				continue
			}
			if f, err := b.ln.File(); err == nil {
				files.sockets[i] = preparedSocket{file: f, binding: b, identity: bindingIdentity(b.boundFileInfo)}
			}
		}
	}
	return files, nil
}

func (f *ResidentFiles) Close() {
	_ = f.listener.Close()
	_ = f.lock.Close()
	for _, s := range f.sockets {
		if s.file != nil {
			_ = s.file.Close()
		}
	}
}

// handoverEnv replaces both tickets and strips hub-configured extra_path
// directories from PATH so exec restarts do not bake transient node.configure
// entries into the replacement image's base PATH. The attach ticket is the same
// for all receivers, including those that only understand bare optional descriptors.
func (f *ResidentFiles) handoverEnv(env []string, fds [4]int) []string {
	clean := make([]string, 0, len(env)+2)
	for _, entry := range env {
		if strings.HasPrefix(entry, residentHandoverEnv+"=") || strings.HasPrefix(entry, residentSocketsEnv+"=") {
			continue
		}
		if p, ok := strings.CutPrefix(entry, "PATH="); ok {
			if base, resident := withoutExtraPath(p); resident {
				entry = "PATH=" + base
			}
		}
		clean = append(clean, entry)
	}
	clean = append(clean, fmt.Sprintf("%s=%d:%d:%d", residentHandoverEnv, os.Getpid(), fds[0], fds[1]))
	if fds[2] != 0 || fds[3] != 0 {
		var slots [2]string
		for i, s := range f.sockets {
			fd := fds[i+2]
			slots[i] = strconv.Itoa(fd)
			if fd != 0 && f.withIdentity {
				slots[i] = fmt.Sprintf("%d,%d,%d", fd, s.identity.device, s.identity.inode)
			}
		}
		clean = append(clean, fmt.Sprintf("%s=%d:%s:%s", residentSocketsEnv, os.Getpid(), slots[0], slots[1]))
	}
	return clean
}

// quiesce stops the owner accepting while exec takes the descriptors. A
// deadline wakes any blocked Accept once. The kernel keeps the backlog.
func (o *socketOwner) quiesce() func() {
	for _, endpoint := range o.endpoints {
		if b := endpoint.binding; b != nil {
			_ = b.ln.SetDeadline(time.Now())
			b.accept.Lock()
		}
	}
	return func() {
		for _, endpoint := range o.endpoints {
			if b := endpoint.binding; b != nil {
				_ = b.ln.SetDeadline(time.Time{})
				b.accept.Unlock()
			}
		}
	}
}

func (f *ResidentFiles) Exec(path string, args, env []string) error {
	f.owner.mu.Lock()
	defer f.owner.mu.Unlock()
	attachBinding, err := f.owner.repairAttachLocked(f.attachPath, "at exec")
	if err != nil {
		return err
	}
	attachFile := f.listener
	if attachBinding != f.attachBinding {
		fresh, err := attachBinding.ln.File()
		if err != nil {
			return err
		}
		defer fresh.Close()
		attachFile = fresh
	}
	// Fd puts every copy in blocking mode. Quiesce first so Darwin's Accept
	// cannot block past its deadline, and leave the backlog for the new image.
	release := f.owner.quiesce()
	defer release()
	files := [4]*os.File{attachFile, f.lock}
	for i, s := range f.sockets {
		// The announcement and drain ran after PrepareExec. Drop this slot
		// if that generation or its directory entry has since changed.
		if s.file != nil && f.owner.endpoints[s.binding.path].binding == s.binding && s.binding.matchesPath() {
			files[i+2] = s.file
		}
	}
	var fds [4]int
	for i, file := range files {
		if file != nil {
			fds[i] = int(file.Fd())
		}
	}
	defer func() {
		for i, fd := range fds { // on failure restore non-blocking accept before releasing the listeners
			if i != 1 && fd != 0 {
				_ = syscall.SetNonblock(fd, true)
			}
		}
	}()
	clean := f.handoverEnv(env, fds)

	// No child may inherit the descriptors between clearing close-on-exec and exec.
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	defer func() {
		for _, fd := range fds {
			if fd != 0 {
				syscall.CloseOnExec(fd)
			}
		}
	}()
	for _, fd := range fds {
		if fd != 0 {
			if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFD, 0); err != nil {
				return err
			}
		}
	}
	return syscall.Exec(path, args, clean)
}
