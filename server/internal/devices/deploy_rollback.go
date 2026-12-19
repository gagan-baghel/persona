package devices

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
)

// Rolling back an ssh install whose node does not come back (#24458). A computer whose node the hub starts over ssh as
// `personad node --stdio` (no update RPC, so no watchdog of its own) gets the new build as remote_bin, the old one kept
// as <remote_bin>.prev, and the reconnect starts it. A build that passed its staged `version` check but never
// reconnects left the computer offline on it until someone restored .prev by hand. Now, when the wait after the install
// ends with the machine still offline, the hub puts .prev back over ssh, only while the installed file still answers
// `version` with the build this deploy installed, reconnects, and the attempt is kept as failed (only a Redeploy tries
// it again). Automatic updates and Redeploys alike; a node back on another build is left as it is.

// rollbackExitNoPrev and rollbackExitReplaced are the rollback script's exits when it leaves the installed file:
// there is no .prev, or the file is not the build this deploy installed (another deploy replaced it since).
const (
	rollbackExitNoPrev   = 6
	rollbackExitReplaced = 7
)

// rollbackScript puts <bin>.prev back over bin when bin still answers `version` with target, and prints the build
// put back. It resolves bin as deployScript does.
func rollbackScript(bin, target string) string {
	return posixCommand("set -e; " + resolveDeployTarget(bin) +
		`if [ ! -f "$b.prev" ]; then echo "no $b.prev to put back" >&2; exit ` + strconv.Itoa(rollbackExitNoPrev) + `; fi; ` +
		`v=$("$b" version 2>/dev/null | head -n 1) || v=; ` +
		`if [ "$v" != ` + shellQuote(target) + ` ]; then echo "$b is not the build this deploy installed ($v): leaving it" >&2; exit ` +
		strconv.Itoa(rollbackExitReplaced) + `; fi; ` +
		`mv -f "$b.prev" "$b"; "$b" version 2>/dev/null | head -n 1 || true`)
}

// rollbackWait bounds the rollback's ssh. A variable so tests shorten it.
var rollbackWait = 60 * time.Second

// rollBackMissedReturn puts the previous build back when the node did not come back after an ssh install: only when
// the wait ended with the machine offline (a node back on another build is not this case), and only over ssh. It
// says whether it did; then the machine is reconnected onto the build put back.
func (m *Machine) rollBackMissedReturn(ctx context.Context, host, remote, target string) bool {
	m.mu.Lock()
	online := m.online
	m.mu.Unlock()
	if online || ctx.Err() != nil {
		return false
	}
	rctx, cancel := context.WithTimeout(ctx, rollbackWait)
	defer cancel()
	out, err := exec.CommandContext(rctx, "ssh", sshArgs(host, rollbackScript(remote, target))...).CombinedOutput()
	said := strings.TrimSpace(string(out))
	if err != nil {
		m.d.logf("[%s] rollback of %s to %s.prev not done: %v %s", m.cfg.ID, remote, remote, err, said)
		return false
	}
	m.d.logf("[%s] node did not come back on %s: put %s back from .prev (%s)", m.cfg.ID, target, remote, said)
	m.reconnect()
	return true
}

// rolledBackErr is the outcome of a deploy rolled back by rollBackMissedReturn.
func rolledBackErr(missed error) error {
	return explain(i18n.Err("devices-deploy.put_back_prev", i18n.Args{"wait": waitText(i18n.Default, deployWait)}), missed)
}
