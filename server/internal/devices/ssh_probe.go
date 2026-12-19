package devices

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

type sshProbeRunner func(context.Context, []string) (string, error)

func probeSSH(ctx context.Context, in devicewire.SSHProbeRequest, run sshProbeRunner) devicewire.SSHProbeOutcome {
	if !in.ValidHost() {
		return devicewire.SSHProbeInvalidHost
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	diagnostic, err := run(ctx, []string{"-n", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
		"-o", "ControlMaster=no", "-o", "ControlPath=none", "-o", "ClearAllForwardings=yes", "--", in.Host, "true"})
	if ctx.Err() != nil {
		return devicewire.SSHProbeTimeout
	}
	if err == nil {
		return devicewire.SSHProbeOK
	}
	if errors.Is(err, exec.ErrNotFound) {
		return devicewire.SSHProbeMissing
	}
	diagnostic = strings.ToLower(diagnostic)
	switch {
	case strings.Contains(diagnostic, "host key verification failed"),
		strings.Contains(diagnostic, "remote host identification has changed"):
		return devicewire.SSHProbeHostKey
	case strings.Contains(diagnostic, "could not resolve hostname"):
		return devicewire.SSHProbeResolve
	case strings.Contains(diagnostic, "permission denied"):
		return devicewire.SSHProbeAuthentication
	case strings.Contains(diagnostic, "timed out"):
		return devicewire.SSHProbeTimeout
	case strings.Contains(diagnostic, "connection refused"):
		return devicewire.SSHProbeRefused
	case strings.Contains(diagnostic, "no route to host"), strings.Contains(diagnostic, "network is unreachable"):
		return devicewire.SSHProbeUnreachable
	default:
		return devicewire.SSHProbeFailed
	}
}

func runSSHProbe(ctx context.Context, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "ssh", args...)
	stopSSHTreeOnCancel(cmd)
	cmd.WaitDelay = shutdownStepTimeout
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	stderr := &cappedBuffer{max: 8 << 10}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	err := cmd.Wait()
	sweepSSHProcessTree(cmd.Process.Pid)
	return stderr.String(), err
}
