package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/acceptloop"
	"github.com/nwverse/persona/server/internal/link"
	"github.com/nwverse/persona/server/internal/osproc"
)

var socketCheckEvery = 15 * time.Second

const (
	socketProbeWait = 300 * time.Millisecond
	socketLockWait  = 2 * time.Second
)

// socketOwner serializes writes to the local endpoints. A resident holds the
// run lock until exit. Standalone takes the same lock for each write transaction.
type socketOwner struct {
	mu        sync.Mutex
	lockPath  string
	lock      *os.File
	logf      func(string, ...any)
	closed    bool
	endpoints map[string]*socketEndpoint
}

func (o *socketOwner) setLogf(logf func(string, ...any)) {
	if logf == nil {
		return
	}
	o.mu.Lock()
	o.logf = logf
	o.mu.Unlock()
}

func (o *socketOwner) logfLocked(format string, args ...any) {
	if o.logf != nil {
		o.logf(format, args...)
		return
	}
	fmt.Fprintf(os.Stderr, "node: "+format+"\n", args...)
}

// Each endpoint keeps its first accept loop through directory-entry repair.
// The owner guards changes to binding, and ready closes at the first binding.
type socketEndpoint struct {
	binding *socketBinding
	ready   chan struct{}
}

func newSocketOwner(lockPath string, lock *os.File, paths ...string) *socketOwner {
	o := &socketOwner{lockPath: lockPath, lock: lock, endpoints: make(map[string]*socketEndpoint, len(paths))}
	for _, path := range paths {
		o.endpoints[path] = &socketEndpoint{ready: make(chan struct{})}
	}
	return o
}

func lockSocketRun(ctx context.Context, path string, wait time.Duration) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := link.LockFileHandle(path, false)
		if !errors.Is(err, link.ErrLocked) || !time.Now().Before(deadline) {
			return f, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (o *socketOwner) write(ctx context.Context, wait time.Duration, change func() error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return net.ErrClosed
	}
	if o.lock == nil {
		f, err := lockSocketRun(ctx, o.lockPath, wait)
		if err != nil {
			return fmt.Errorf("node socket write lock %s: %w", o.lockPath, err)
		}
		defer f.Close()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return change()
}

// socketBinding records the directory entry created by bind. Every accepted
// connection keeps this identity even after the path changes.
type socketBinding struct {
	path          string
	ln            *osproc.UnixListener
	boundFileInfo os.FileInfo
	accept        sync.Mutex // excludes Accept while exec changes the descriptor's blocking mode
}

func (b *socketBinding) Accept() (net.Conn, error) {
	b.accept.Lock()
	defer b.accept.Unlock()
	return b.ln.Accept()
}

func (b *socketBinding) Addr() net.Addr { return b.ln.Addr() }

func (b *socketBinding) Close() error { return b.ln.Close() }

// socketEntry never follows the final path component. Snapshot the identity
// before probing, including on Windows where SameFile first loads it lazily.
func socketEntry(path string) (os.FileInfo, error) {
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, err
	case fi.Mode()&os.ModeSocket == 0:
		return nil, fmt.Errorf("preserving %s: path is not a socket (%s)", path, fi.Mode())
	case !os.SameFile(fi, fi):
		return nil, fmt.Errorf("cannot identify socket at %s", path)
	default:
		return fi, nil
	}
}

func (b *socketBinding) matchesPath() bool {
	fi, err := socketEntry(b.path)
	return err == nil && os.SameFile(fi, b.boundFileInfo)
}

// probeSocket checks only an unfamiliar entry. The optional application probe
// is for standby's ping contract. Any other socket must explicitly refuse.
func probeSocket(ctx context.Context, path string, ping func(net.Conn) bool) error {
	dialer := net.Dialer{Timeout: socketProbeWait}
	c, err := dialer.DialContext(ctx, "unix", path)
	if connectionRefused(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("preserving %s: probing socket: %w", path, err)
	}
	defer c.Close()
	if ping != nil {
		stop := context.AfterFunc(ctx, func() { _ = c.Close() })
		defer stop()
		if !ping(c) {
			return ctx.Err()
		}
	}
	return fmt.Errorf("preserving %s: a node is already listening", path)
}

// removeSocketEntry changes only the entry observed under the run lock. The
// second lookup also detects changes by programs that do not take the lock.
func removeSocketEntry(path string, observed os.FileInfo) error {
	now, err := socketEntry(path)
	if err != nil {
		return err
	}
	if (observed == nil && now != nil) || (observed != nil && !os.SameFile(observed, now)) {
		return fmt.Errorf("preserving %s: socket path changed during check", path)
	}
	if now != nil {
		return os.Remove(path)
	}
	return nil
}

// bindSocket runs inside the write gate. A failed bind or permission check
// never publishes a binding. A listener close must never unlink a later entry.
func bindSocket(ctx context.Context, path string, observed os.FileInfo, hook bool) (*socketBinding, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if hook {
		if err := prepareNodeSocketDir(path); err != nil {
			return nil, err
		}
	} else if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := removeSocketEntry(path, observed); err != nil {
		return nil, err
	}
	raw, err := osproc.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	ln := raw.(*osproc.UnixListener)
	ln.SetUnlinkOnClose(false)
	fi, err := socketEntry(path)
	if err == nil && fi == nil {
		err = os.ErrNotExist
	}
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("recording binding at %s: %w", path, err)
	}
	b := &socketBinding{path: path, ln: ln, boundFileInfo: fi}
	err = os.Chmod(path, 0o600)
	if err == nil && hook {
		err = verifyNodeSocketDACL(path)
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		b.discard()
		return nil, err
	}
	if !b.matchesPath() {
		_ = ln.Close()
		return nil, fmt.Errorf("socket path %s changed during bind", path)
	}
	return b, nil
}

// discard rolls back an unpublished binding, still under the write gate.
func (b *socketBinding) discard() {
	_ = b.ln.Close()
	_ = removeSocketEntry(b.path, b.boundFileInfo)
}

func (o *socketOwner) hasEndpoint(path string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	_, ok := o.endpoints[path]
	return ok
}

func (o *socketOwner) binding(path string) *socketBinding {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.endpoints[path].binding
}

func (o *socketOwner) check(ctx context.Context, path string, hook bool, wait time.Duration) error {
	_, err := o.checkReason(ctx, path, hook, wait)
	return err
}

func (o *socketOwner) checkReason(ctx context.Context, path string, hook bool, wait time.Duration) (string, error) {
	if b := o.binding(path); b != nil && b.matchesPath() {
		return "", nil
	}
	var reason string
	err := o.write(ctx, wait, func() error {
		// A resident starting beside a standalone may take a hook path that
		// accepts connections but no longer answers. Repair of an owned
		// path always preserves a live replacement.
		var ping func(net.Conn) bool
		if hook && o.lock != nil && o.endpoints[path].binding == nil {
			ping = answersPing
		}
		var err error
		reason, err = o.listenReasonLocked(ctx, path, hook, ping)
		return err
	})
	return reason, err
}

func (o *socketOwner) listenLocked(ctx context.Context, path string, hook bool, ping func(net.Conn) bool) error {
	_, err := o.listenReasonLocked(ctx, path, hook, ping)
	return err
}

func (o *socketOwner) listenReasonLocked(ctx context.Context, path string, hook bool, ping func(net.Conn) bool) (string, error) {
	fi, err := socketEntry(path)
	if err != nil {
		return "", err
	}
	old := o.endpoints[path].binding
	if old != nil && os.SameFile(fi, old.boundFileInfo) {
		return "", nil
	}
	if fi != nil {
		if err := probeSocket(ctx, path, ping); err != nil {
			return "", err
		}
	}
	b, err := bindSocket(ctx, path, fi, hook)
	if err != nil {
		return "", err
	}
	o.installLocked(b)
	if old == nil {
		return "", nil
	}
	if fi == nil {
		return "vanished", nil
	}
	return "replaced by one nothing answers on", nil
}

func (o *socketOwner) installLocked(b *socketBinding) {
	endpoint := o.endpoints[b.path]
	old := endpoint.binding
	endpoint.binding = b
	if old == nil {
		close(endpoint.ready)
	} else {
		_ = old.Close()
	}
}

// claimStandalone checks both paths before binding either and rolls back a
// partial bind before releasing the lock. The live pair claims the endpoints
// while leaving the run lock available to a resident that starts later.
func (o *socketOwner) claimStandalone(ctx context.Context, config LocalConfig) error {
	return o.write(ctx, socketLockWait, func() error {
		paths := [2]string{config.HookPath, config.RuntimePath}
		var existing [2]os.FileInfo
		for i, path := range paths {
			fi, err := socketEntry(path)
			if err != nil {
				return err
			}
			if fi != nil {
				if err := probeSocket(ctx, path, nil); err != nil {
					return err
				}
			}
			existing[i] = fi
		}
		hook, err := bindSocket(ctx, paths[0], existing[0], true)
		if err != nil {
			return err
		}
		runtime, err := bindSocket(ctx, paths[1], existing[1], false)
		if err != nil {
			hook.discard()
			return err
		}
		o.installLocked(hook)
		o.installLocked(runtime)
		return nil
	})
}

// serve is the endpoint's only accept loop. Closing a replaced binding wakes
// the loop to take up the new one. Accepted streams keep running independently.
func (o *socketOwner) serve(ctx context.Context, path string, logf func(string, ...any), start func(), handle func(net.Conn, *socketBinding)) {
	select {
	case <-ctx.Done():
		return
	case <-o.endpoints[path].ready:
	}
	if start != nil && ctx.Err() == nil {
		start()
	}
	for b := o.binding(path); ctx.Err() == nil; {
		stopped := make(chan struct{})
		stop := context.AfterFunc(ctx, func() {
			// Leave the listener and its kernel backlog with the owner.
			_ = b.ln.SetDeadline(time.Now())
			close(stopped)
		})
		acceptloop.Run(ctx, b, logf, func(c net.Conn) { handle(c, b) })
		if !stop() {
			<-stopped
		}
		next := o.binding(path)
		if b == next {
			return
		}
		b = next
	}
}
