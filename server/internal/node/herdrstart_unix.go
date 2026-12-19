//go:build !windows

package node

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nwverse/persona/server/internal/fslock"
	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/osproc"
)

// launchHerdrServer starts `herdr server` in the user's clean login shell (herdrServerArgv), in its own session so it
// outlives the node: launchd and `systemctl --user restart` of the node must not take herdr and every agent in it
// along. On Linux with a systemd user manager, when a persistent user unit (persona-herdr.service) is installed and
// enabled (or already active/activating) for the default server, startup is delegated to `systemctl --user start`
// instead of spawning a competing transient unit that would steal herdr's socket. Otherwise, under a systemd user
// manager it runs as a transient unit of its own (systemd-run --user): a stop of the node's unit kills its whole
// cgroup, a new session or not. exited reports when the launched process ends (the server itself; systemd-run, which
// returns once the unit started; nil when delegated to the persistent systemd unit).
func launchHerdrServer(ctx context.Context, bin, sock string) (<-chan error, error) {
	return launchHerdrServerWith(ctx, bin, sock, herdrOps)
}

func launchHerdrServerWith(ctx context.Context, bin, sock string, ops herdrLauncherOps) (<-chan error, error) {
	session := herdr.Session()
	if session == "" && os.Getenv("HERDR_SOCKET_PATH") == "" {
		if handled, err := tryStartHerdrSystemdService(ctx, herdrServiceUnit, ops); handled {
			return nil, err
		}
	}
	shell := userShell()
	env := withHerdrSession(herdrServerEnv(os.Environ(), shell, herdrToolDirs(homeDir())), session)
	argv := herdrServerArgv(shell, bin, env)
	sd, viaSystemd := systemdRunWith(ops)
	if viaSystemd {
		unit := []string{sd, "--user", "--quiet", "--collect", "--unit=" + herdrUnitOf(session)}
		if ops.systemdVersion != nil && ops.systemdVersion() >= serviceOOMPolicyVersion {
			// One pane's OOM kill must not make systemd stop the server and every Agent left in it (#18675).
			unit = append(unit, "-p", "OOMPolicy=continue")
		}
		argv = append(unit, argv...)
	}
	logDir, err := localpath.PrivateCacheDir("herdr")
	if err != nil {
		return nil, fmt.Errorf("herdr server log: %w", err)
	}
	log := filepath.Join(logDir, herdrUnitOf(session)+".log")
	return ops.startProcess(argv, env, homeDir(), log, viaSystemd)
}

func startHerdrProcess(argv, env []string, dir, logPath string, viaSystemd bool) (<-chan error, error) {
	out, err := openHerdrLog(logPath)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...) // not CommandContext: the server outlives the request that started it
	cmd.Env = env
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = osproc.DetachedAttr()
	if err := cmd.Start(); err != nil {
		out.Close()
		return nil, fmt.Errorf("start herdr server: %w", err)
	}
	exited := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		out.Close()
		if err != nil {
			if tail := logTail(logPath, 600); tail != "" {
				err = fmt.Errorf("%w: %s", err, tail)
			}
		}
		if err != nil || !viaSystemd { // systemd-run returning nil only means the unit started
			exited <- err
		}
	}()
	return exited, nil
}

// openHerdrLog opens the server's log for one start, emptied. It does not follow a symlink, does not wait on a FIFO
// and refuses anything but a regular file of this user, so a name someone else put there can neither redirect the
// output nor make the open hang. O_NONBLOCK is only for the open: it is cleared before the file becomes the server's
// stdout and stderr, which would otherwise inherit it.
func openHerdrLog(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, fmt.Errorf("herdr server log: %w", err)
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || !osproc.OwnedByMe(st) {
		f.Close()
		return nil, fmt.Errorf("herdr server log: %s is not a regular file of this user", path)
	}
	err = syscall.SetNonblock(int(f.Fd()), false)
	if err == nil {
		err = f.Truncate(0)
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("herdr server log: %w", err)
	}
	return f, nil
}

// herdrUnit is the transient systemd unit the default server runs as when no persistent systemd user service manages
// it: one name, so a second start while it runs fails. A server of a herdr session (a custom data directory's,
// herdr.Session) is a unit of its own, so the servers of two nodes on one account do not stop each other from starting;
// its log file is too.
const herdrUnit = "persona-herdr-server"

// herdrServiceUnit is the persistent systemd user service that manages the default herdr server when installed on Linux.
const herdrServiceUnit = "persona-herdr.service"

// herdrSystemdProbeWait bounds a single `systemctl --user show` probe so a broken user bus cannot hang startup.
var herdrSystemdProbeWait = 5 * time.Second

// herdrLauncherOps abstracts the OS and systemd commands used by launchHerdrServer so unit tests can exercise every
// branch without invoking real systemd or spawning a real herdr server.
type herdrLauncherOps struct {
	hasSystemdUser func() bool
	lookPath       func(file string) (string, error)
	runSystemctl   func(ctx context.Context, bin string, args ...string) ([]byte, error)
	startProcess   func(argv, env []string, dir, logPath string, viaSystemd bool) (<-chan error, error)
	// systemdVersion is the user manager's systemd version (0: unknown; nil: not asked).
	systemdVersion func() int
}

// serviceOOMPolicyVersion is the first systemd whose service units take OOMPolicy=.
const serviceOOMPolicyVersion = 243

var herdrOps = defaultHerdrLauncherOps()

func defaultHerdrLauncherOps() herdrLauncherOps {
	return herdrLauncherOps{
		hasSystemdUser: systemdUserManagerAvailable,
		lookPath:       exec.LookPath,
		runSystemctl: func(ctx context.Context, bin string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, bin, args...).CombinedOutput()
		},
		startProcess:   startHerdrProcess,
		systemdVersion: sync.OnceValue(systemdVersionOf),
	}
}

type systemdUnitState struct {
	loadState     string
	unitFileState string
	activeState   string
}

func parseSystemdUnitState(show string) (systemdUnitState, bool) {
	var s systemdUnitState
	var seen bool
	for _, line := range strings.Split(show, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "LoadState":
			s.loadState = v
			seen = true
		case "UnitFileState":
			s.unitFileState = v
			seen = true
		case "ActiveState":
			s.activeState = v
			seen = true
		}
	}
	return s, seen
}

func (s systemdUnitState) activeOrStarting() bool {
	switch s.activeState {
	case "active", "activating", "reloading", "refreshing":
		return true
	}
	return false
}

func (s systemdUnitState) managed() bool {
	if s.loadState != "loaded" {
		return false
	}
	if s.activeOrStarting() {
		return true
	}
	switch s.unitFileState {
	case "enabled", "enabled-runtime", "static", "alias", "indirect", "generated":
		return true
	}
	return false
}

// tryStartHerdrSystemdService delegates default herdr startup to a persistent systemd user unit when one is loaded and
// enabled or already active/activating. Returns handled=true when the unit owns the lifecycle (whether already
// active/activating, started cleanly, or failed to start) so callers never launch a competing transient systemd-run
// unit on top of it. Returns handled=false when no such managed unit applies and the caller should fall back to
// systemd-run or a direct detached launch.
func tryStartHerdrSystemdService(ctx context.Context, unit string, ops herdrLauncherOps) (bool, error) {
	if !ops.hasSystemdUser() {
		return false, nil
	}
	systemctlBin, err := ops.lookPath("systemctl")
	if err != nil {
		return false, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, herdrSystemdProbeWait)
	defer cancel()
	out, err := ops.runSystemctl(probeCtx, systemctlBin, "--user", "show", "-p", "LoadState", "-p", "UnitFileState", "-p", "ActiveState", "--", unit)
	if err != nil {
		if ctx.Err() != nil {
			return true, ctx.Err()
		}
		return false, nil
	}
	state, ok := parseSystemdUnitState(string(out))
	if !ok || !state.managed() {
		return false, nil
	}
	if state.activeOrStarting() {
		return true, nil
	}
	startCtx, startCancel := context.WithTimeout(ctx, herdrReadyWait)
	defer startCancel()
	startOut, err := ops.runSystemctl(startCtx, systemctlBin, "--user", "start", unit)
	if err != nil {
		if detail := strings.Join(strings.Fields(string(startOut)), " "); detail != "" {
			return true, fmt.Errorf("start systemd unit %s: %w: %s", unit, err, detail)
		}
		return true, fmt.Errorf("start systemd unit %s: %w", unit, err)
	}
	return true, nil
}

// herdrUnitOf is the unit (and log file) name of the server of session ("" the default one).
func herdrUnitOf(session string) string {
	if session == "" {
		return herdrUnit
	}
	return herdrUnit + "-" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '_' // systemd unit names allow little more than these
	}, session)
}

func systemdUserManagerAvailable() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	rt := os.Getenv("XDG_RUNTIME_DIR")
	if rt == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(rt, "systemd", "private"))
	return err == nil
}

// systemdRun is systemd-run when the node runs under a systemd user manager (Linux).
func systemdRun() (string, bool) {
	return systemdRunWith(herdrOps)
}

func systemdRunWith(ops herdrLauncherOps) (string, bool) {
	if !ops.hasSystemdUser() {
		return "", false
	}
	p, err := ops.lookPath("systemd-run")
	return p, err == nil
}

// herdrPaneShell is the login shell herdr inherited from the node. A new classic herdr pane refines this fallback with
// its foreground process and [terminal] default_shell (freshPaneShells); resume_argv has no foreground query and keeps
// this fallback. A var for tests.
var herdrPaneShell = sync.OnceValue(userShell)

// herdrRestoreShells are the shells that read a resume_argv after herdr restarts (herdrresume.go): herdrPaneShell, as
// for a new pane. A var for tests.
var herdrRestoreShells = func(string) []string { return []string{herdrPaneShell()} }

// userShell is the user's login shell: $SHELL, else the account's (launchd does not set SHELL), else zsh / sh.
func userShell() string {
	if s := os.Getenv("SHELL"); strings.HasPrefix(s, "/") {
		return s
	}
	if s := accountShell(); s != "" {
		return s
	}
	for _, s := range []string{"/bin/zsh", "/bin/bash"} {
		if _, err := os.Stat(s); err == nil {
			return s
		}
	}
	return "/bin/sh"
}

// accountShell is the login shell of the account the node runs as, from the directory service (macOS) or passwd.
func accountShell() string {
	user := os.Getenv("USER")
	if runtime.GOOS == "darwin" && user != "" {
		out, err := exec.Command("/usr/bin/dscl", ".", "-read", "/Users/"+user, "UserShell").Output()
		if err == nil {
			if f := strings.Fields(string(out)); len(f) == 2 && strings.HasPrefix(f[1], "/") {
				return f[1]
			}
		}
		return ""
	}
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return ""
	}
	uid := fmt.Sprint(os.Getuid())
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Split(l, ":"); len(f) >= 7 && f[2] == uid && strings.HasPrefix(f[6], "/") {
			return f[6]
		}
	}
	return ""
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

// logTail is the last n bytes of a file, on one line.
func logTail(path string, n int) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// lockHerdrDir locks herdr's config directory for one start (flock on the directory: no lock file left behind).
func lockHerdrDir(dir string) (func(), error) {
	return fslock.LockDir(dir, "")
}
