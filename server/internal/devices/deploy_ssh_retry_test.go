//go:build !windows

package devices

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// An ssh install that ssh gives up on before its session opens is started again (deploy_ssh_retry.go, #24458).

// dropInstalls puts an ssh in front of the rig's that fails the first drops installs (the deploy script, gzip on stdin)
// as ssh does when it gives up: msg on stderr and status 255, with nothing run. It returns the file each install's try
// is counted in.
func dropInstalls(t *testing.T, r *sshRig, drops int, msg string) (tries string) {
	t.Helper()
	dir := t.TempDir()
	tries = filepath.Join(dir, "tries")
	stub := shellQuote(filepath.Join(filepath.Dir(r.calls), "ssh"))
	script := "#!/bin/sh\ncase \"$*\" in *'gzip -dc'*) ;; *) exec " + stub + " \"$@\";; esac\n" +
		"echo try >> " + shellQuote(tries) + "\n" +
		"if [ \"$(wc -l < " + shellQuote(tries) + ")\" -le " + strconv.Itoa(drops) + " ]; then printf '%s\\n' " +
		shellQuote(msg) + " >&2; exit 255; fi\n" +
		"exec " + stub + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return tries
}

func installTries(t *testing.T, tries string) int {
	t.Helper()
	b, err := os.ReadFile(tries)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(b), "try")
}

func withSSHInstallBackoff(t *testing.T, backoff time.Duration) {
	t.Helper()
	prev := sshInstallBackoff
	sshInstallBackoff = backoff
	t.Cleanup(func() { sshInstallBackoff = prev })
}

// A computer's sshd closed the install's connection before the session opened, five seconds into an automatic
// update: the update failed, and as a failed automatic update is not sent again the computer kept its old build. The
// install is started again, and the update goes through.
func TestAutomaticUpdateInstallsAgainWhenSSHDropsTheConnectionFirst(t *testing.T) {
	withSSHInstallBackoff(t, 10*time.Millisecond)
	r := newSSHRig(t, false, false)
	tries := dropInstalls(t, r, 1, "Connection closed by 192.0.2.7 port 22")
	r.d.mu.Lock()
	r.d.cfg.AutoUpdateNodes = true
	r.d.mu.Unlock()
	if err := r.m.startAutoDeploy(); err != nil {
		t.Fatal(err)
	}
	waitMachine(t, r.m, 30*time.Second, func(s proto.Machine) bool { return !s.Deploying })
	if e := r.m.snapshot().DeployError; e != "" {
		t.Fatalf("the update failed: %s", e)
	}
	if record, found := r.record(t); !found || record.State != "succeeded" {
		t.Fatalf("kept outcome: %+v found=%v", record, found)
	}
	if v := r.installed(t); v != "hub-build" {
		t.Fatalf("remote_bin runs %q, want hub-build", v)
	}
	if n := installTries(t, tries); n != 2 {
		t.Fatalf("install tried %d times, want 2", n)
	}
}

// A machine whose sshd keeps refusing is tried sshInstallTries times, and the update fails with ssh's own words.
func TestInstallGivesUpAfterItsTries(t *testing.T) {
	withSSHInstallBackoff(t, 10*time.Millisecond)
	r := newSSHRig(t, false, false)
	const msg = "kex_exchange_identification: read: Connection reset by peer"
	tries := dropInstalls(t, r, 100, msg)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	err := r.d.Redeploy(ctx, "box")
	if err == nil || !strings.Contains(err.Error(), "Connection reset by peer") {
		t.Fatalf("Redeploy: %v, want ssh's words", err)
	}
	if n := installTries(t, tries); n != sshInstallTries {
		t.Fatalf("install tried %d times, want %d", n, sshInstallTries)
	}
	if v := r.installed(t); v != "old-build" {
		t.Fatalf("remote_bin runs %q, want old-build", v)
	}
}

// Once the session is open the script may have replaced the binary and kept the old one as .prev: a connection lost
// then is not tried again, which would make the new build the .prev a rollback puts back.
func TestInstallIsNotStartedAgainOnceTheSessionOpened(t *testing.T) {
	withSSHInstallBackoff(t, 10*time.Millisecond)
	r := newSSHRig(t, false, false)
	tries := dropInstalls(t, r, 100, "Connection to box.invalid closed by remote host.")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	if err := r.d.Redeploy(ctx, "box"); err == nil {
		t.Fatal("Redeploy of a dropped install: no error")
	}
	if n := installTries(t, tries); n != 1 {
		t.Fatalf("install tried %d times, want 1", n)
	}
}

// sshBeforeSession takes only ssh's own status with its words for giving up before the session.
func TestSSHBeforeSession(t *testing.T) {
	exited := func(code int) error {
		err := exec.Command("sh", "-c", "exit "+strconv.Itoa(code)).Run()
		if err == nil {
			t.Fatalf("exit %d: no error", code)
		}
		return err
	}
	banner := "Authorized use only.\n"
	for _, c := range []struct {
		out  string
		code int
		want bool
	}{
		{"Connection closed by 192.0.2.7 port 22\n", 255, true},
		{banner + "Connection closed by 192.0.2.7 port 22\r\n", 255, true}, // after the server's pre-login banner
		{"Connection reset by 192.0.2.7 port 22\n", 255, true},
		{"kex_exchange_identification: Connection closed by remote host\nConnection closed by 192.0.2.7 port 22\n", 255, true},
		{"kex_exchange_identification: read: Connection reset by peer\n", 255, true},
		{"ssh: connect to host box.invalid port 22: Connection refused\n", 255, true},
		{"ssh: connect to host box.invalid port 22: Operation timed out\n", 255, true},
		{"Connection timed out during banner exchange\n", 255, true},
		{"banner exchange: Connection to 192.0.2.7 port 22: invalid format\n", 255, true},
		{"Connection to box.invalid closed by remote host.\n", 255, false}, // the session was open
		{"client_loop: send disconnect: Broken pipe\n", 255, false},
		{"me@box.invalid: Permission denied (publickey).\n", 255, false},
		{"Host key verification failed.\n", 255, false},
		{"", 255, false},
		{"Connection closed by 192.0.2.7 port 22\n", 4, false}, // the remote script's status, not ssh's
	} {
		if got := sshBeforeSession(exited(c.code), c.out); got != c.want {
			t.Errorf("status %d, %q: %v, want %v", c.code, c.out, got, c.want)
		}
	}
	if sshBeforeSession(context.DeadlineExceeded, "Connection closed by 192.0.2.7 port 22") {
		t.Error("an error that is not ssh's exit taken as one")
	}
}
