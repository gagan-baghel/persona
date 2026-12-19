package devices

import (
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

// The ssh relay of a computer whose node is a resident persona-node (#24327). The hub starts remote_bin
// (`personad node --stdio`) over ssh for each connection, and it relays the connection to the resident node when one
// listens (node.Relay). An update of the resident node replaces the resident's own executable, never the relay's, so
// the relay kept whatever build an update left while it served a connection itself. It is not just a pipe: when no
// resident node listens it serves the connection, and moves it to a resident node that starts later (#24268), which
// only a build with that change does. After the resident node's update succeeds, the relay is brought to the hub's
// build too.

// relayVersionWait bounds reading the relay's build over ssh. A variable so tests shorten it.
var relayVersionWait = 30 * time.Second

// relayIsScript is relayVersionScript's answer for a remote_bin that is a script: a wrapper that sets the node's
// environment and execs another personad, which no deploy replaces (deployExitWrapper).
const relayIsScript = "#!"

// relayVersionScript prints the first line of remote_bin's `version`, or relayIsScript for a script.
func relayVersionScript(remote string) string {
	return posixCommand("b=" + remoteShellPath(remote) + `; if [ -f "$b" ] && [ "$(head -c 2 "$b")" = '#!' ]; then ` +
		`echo '` + relayIsScript + `'; exit 0; fi; "$b" version 2>/dev/null | head -n 1`)
}

// refreshRelay brings m's relay to the hub's personad build when its connection goes over ssh to a resident node that
// runs persona-node (a resident running personad runs remote_bin itself, which its update replaced). It reads the
// relay's build and sends the hub's personad package for the platform only when that differs: the hub's own build,
// never a stand-in release, installed as the ssh deploy installs (staged, self-tested, kept as .prev). It reports
// nothing back: a script, an answer it cannot read or a failed install is logged, and the resident node's update stays
// as it was.
func (m *Machine) refreshRelay(ctx context.Context) {
	m.mu.Lock()
	info, via, derived := m.info, m.via, m.derived
	m.mu.Unlock()
	if via != "ssh" || derived || info.Program != nodeproto.ProgramPersonaNode || info.OS == "" || info.Arch == "" {
		return
	}
	remote := m.cfg.RemoteBin
	if remote == "" {
		remote = defaultRemoteBin
	}
	host, err := m.deployHost()
	if err == nil {
		err = validateRemotePath(remote)
	}
	if err != nil {
		m.d.logf("[%s] relay %s left as it is: %v", m.cfg.ID, remote, err)
		return
	}
	pkg, err := m.d.nodePackageFor(ctx, info.OS, info.Arch, nodeproto.ProgramPersonad)
	if err != nil || pkg.Fallback || pkg.Version != m.d.hubVersion() {
		m.d.logf("[%s] relay %s left as it is: no personad build of the hub's version for %s/%s (%v)", m.cfg.ID, remote,
			info.OS, info.Arch, err)
		return
	}
	vctx, cancel := context.WithTimeout(ctx, relayVersionWait)
	out, err := exec.CommandContext(vctx, "ssh", sshArgs(host, relayVersionScript(remote))...).Output()
	cancel()
	have := strings.TrimSpace(string(out))
	switch {
	case err != nil || have == "":
		m.d.logf("[%s] relay %s left as it is: its build could not be read (%v)", m.cfg.ID, remote, err)
		return
	case have == relayIsScript:
		m.d.logf("[%s] relay %s left as it is: it is a script (update the personad it runs)", m.cfg.ID, remote)
		return
	case have == pkg.Version:
		return
	}
	var bin string
	if pkg.development != nil {
		bin, _, err = m.d.fetchDevelopment(ctx, pkg)
	} else {
		bin, err = m.d.fetchPackage(ctx, pkg)
	}
	if err == nil {
		err = m.sshInstall(ctx, host, remote, bin, false)
	}
	if err != nil {
		m.d.logf("[%s] relay %s left at %s: %v", m.cfg.ID, remote, have, err)
		return
	}
	m.d.logf("[%s] relay %s: %s, was %s", m.cfg.ID, remote, pkg.Version, have)
}
