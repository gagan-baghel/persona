package devices

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// An ssh install (sshInstall: the deploy of a node the hub starts over ssh, and of a resident node's ssh relay) is one
// ssh session that streams the build to deployScript. A computer's sshd now and then drops a connection before the
// session opens (its MaxStartups throttle, a per-source penalty, a network blip), and one such drop failed the whole
// update (#24458: "Connection closed by <address> port 22" five seconds into an automatic update). A failed automatic
// update is not sent again (offerHubBuild), so the computer kept its old build until someone pressed Redeploy, though
// the hub's own connection to it was back seconds later. Nothing ran on the machine then, so the install is tried again.

// sshInstallTries is how many times sshInstall starts ssh at most. sshInstallBackoff is the wait before the second
// try, and each later try waits that much longer than the one before (variables for tests).
var (
	sshInstallTries   = 3
	sshInstallBackoff = 3 * time.Second
)

// sshInstall installs bin at remote on host (sshInstallOnce), starting ssh again, up to sshInstallTries times in all,
// while it gives up before its session opens; the hub's log says each retry. Any other failure is final: once the
// session is open the script may have replaced the binary and kept the old one as .prev, and running it again would
// make the new build the .prev that a rollback puts back.
func (m *Machine) sshInstall(ctx context.Context, host, remote, bin string, guard bool) error {
	for try := 1; ; try++ {
		beforeSession, err := sshInstallOnce(ctx, host, remote, bin, guard)
		if err == nil || !beforeSession || try >= sshInstallTries {
			return err
		}
		wait := time.Duration(try) * sshInstallBackoff
		m.d.logf("[%s] install over ssh: %v; trying again in %s (try %d of %d)", m.cfg.ID, err, wait, try+1, sshInstallTries)
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// sshBeforeSessionPrefixes start the lines OpenSSH's client writes when it gives up before a session opens.
var sshBeforeSessionPrefixes = []string{
	"ssh: connect to host ",                       // the connection was refused, timed out or found no route
	"kex_exchange_identification: ",               // closed or reset before the server's banner (sshd's MaxStartups)
	"banner exchange: ",                           // what answered is not an ssh server
	"Connection timed out during banner exchange", // the server's banner did not come in time
	"Connection closed by ",                       // closed during the key exchange or authentication: "… <address> port <n>"
	"Connection reset by ",                        // reset then
}

// sshBeforeSession: ssh exited with its own status, 255, and said it gave up before its session opened (a line that
// starts with one of sshBeforeSessionPrefixes), so the remote command never ran. A connection lost once the session is
// open says "Connection to <host> closed by remote host." or names client_loop, and a refused key ("Permission denied")
// or host key ("Host key verification failed.") will not change by trying again: none of those is.
func sshBeforeSession(err error, out string) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 255 {
		return false
	}
	for line := range strings.Lines(out) {
		line = strings.TrimSpace(line)
		for _, prefix := range sshBeforeSessionPrefixes {
			if strings.HasPrefix(line, prefix) {
				return true
			}
		}
	}
	return false
}
