package osproc

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// RunnerCommand prepares a runner outside the node's service lifetime. A user
// scope escapes the node's cgroup; without a user manager, a new session is the
// best available fallback. The caller owns starting and waiting for the command.
//
// Every launch gets a scope of its own (runnerLaunchUnit), collected when it ends
// however it ends: the previous runner of the same conversation may still be
// leaving its scope, or have left it failed after a forced stop, and a unit name
// fixed per conversation would make systemd-run refuse the next launch, so the
// runner would exit before its bootstrap handshake.
func RunnerCommand(binary string, args []string, id string) *exec.Cmd {
	if run, err := exec.LookPath("systemd-run"); err == nil && runnerUserManagerAvailable() {
		argv := []string{"--user", "--scope", "--collect", "--unit=" + runnerLaunchUnit(id), "--", binary}
		cmd := exec.Command(run, append(argv, args...)...)
		cmd.SysProcAttr = DetachedAttr()
		return cmd
	}
	cmd := exec.Command(binary, args...)
	cmd.SysProcAttr = DetachedAttr()
	return cmd
}

func runnerUserManagerAvailable() bool {
	// Looking up systemd-run alone does not prove a user bus/manager exists (for
	// example, on WSL or in containers). Bound the bus probe on broken setups.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", "--user", "show-environment").Run() == nil
}

// runnerLaunchUnit is one launch's scope name: the conversation's runnerUnit and a
// random suffix, so concurrent or back-to-back launches never share a unit.
func runnerLaunchUnit(id string) string {
	var nonce [4]byte
	_, _ = rand.Read(nonce[:]) // never fails: crypto/rand fills b entirely or crashes the program
	return runnerUnit(id) + "-" + hex.EncodeToString(nonce[:])
}

func runnerUnit(id string) string {
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, id)
	if len(safe) > 160 {
		safe = safe[:160]
	}
	// Keep distinct IDs distinct even when sanitizing or truncating loses bytes.
	sum := sha256.Sum256([]byte(id))
	return fmt.Sprintf("persona-runner-%s-%x", safe, sum[:8])
}
