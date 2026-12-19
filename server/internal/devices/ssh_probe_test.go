package devices

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestSSHProbeUsesOneLiteralHostAndABoundedNoninteractiveCommand(t *testing.T) {
	for _, host := range []string{"", "-option", " host", "host ", "host\n", "host\r", "host\t", "host\x00",
		"host\u00a0", "host\u200b", "host:22", "user@host", "ssh://host", "host/path", "host;extra",
		"host$(extra)", "host%h", "host*name", "host\\name", "host[0]", strings.Repeat("a", 254)} {
		out := probeSSH(context.Background(), devicewire.SSHProbeRequest{Host: host}, func(context.Context, []string) (string, error) {
			t.Fatalf("invalid host %q reached SSH", host)
			return "", nil
		})
		if out != devicewire.SSHProbeInvalidHost {
			t.Errorf("probe %q: got %q, want invalid_ssh_host", host, out)
		}
	}

	host := "_Build-Linux.example"
	out := probeSSH(context.Background(), devicewire.SSHProbeRequest{Host: host}, func(ctx context.Context, args []string) (string, error) {
		want := []string{"-n", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
			"-o", "ControlMaster=no", "-o", "ControlPath=none", "-o", "ClearAllForwardings=yes", "--", host, "true"}
		if !slices.Equal(args, want) {
			t.Errorf("args %q, want %q", args, want)
		}
		if until, ok := ctx.Deadline(); !ok || time.Until(until) <= 0 || time.Until(until) > 12*time.Second {
			t.Errorf("invalid probe deadline: %v (present: %t)", until, ok)
		}
		return "", nil
	})
	if out != devicewire.SSHProbeOK {
		t.Errorf("probe: got %q, want ok", out)
	}
}

func TestSSHProbeClassifiesFailuresWithoutReturningDiagnostics(t *testing.T) {
	failed := errors.New("ssh exited")
	for _, tc := range []struct {
		want   devicewire.SSHProbeOutcome
		stderr string
		err    error
	}{
		{devicewire.SSHProbeMissing, "", exec.ErrNotFound},
		{devicewire.SSHProbeHostKey, "Host key verification failed.", failed},
		{devicewire.SSHProbeHostKey, "REMOTE HOST IDENTIFICATION HAS CHANGED!", failed},
		{devicewire.SSHProbeAuthentication, "alias: Permission denied (publickey).", failed},
		{devicewire.SSHProbeResolve, "ssh: Could not resolve hostname alias", failed},
		{devicewire.SSHProbeTimeout, "ssh: connect to host alias: Connection timed out", failed},
		{devicewire.SSHProbeRefused, "ssh: connect to host alias: Connection refused", failed},
		{devicewire.SSHProbeUnreachable, "ssh: connect to host alias: No route to host", failed},
		{devicewire.SSHProbeFailed, "remote command unavailable", failed},
	} {
		t.Run(string(tc.want)+"/"+tc.stderr, func(t *testing.T) {
			got := probeSSH(context.Background(), devicewire.SSHProbeRequest{Host: "alias"}, func(context.Context, []string) (string, error) {
				return tc.stderr, tc.err
			})
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	got := probeSSH(ctx, devicewire.SSHProbeRequest{Host: "alias"}, func(ctx context.Context, _ []string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	})
	if got != devicewire.SSHProbeTimeout {
		t.Fatalf("expired context: got %q, want ssh_timeout", got)
	}
}
