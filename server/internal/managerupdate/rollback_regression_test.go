package managerupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunRollbackSucceedsWhenContextCanceledDuringKickstart(t *testing.T) {
	c, p := fixture(t)
	prepare(t, p)

	ctx, cancel := context.WithCancel(context.Background())
	old := c.Command
	kickstarts := 0
	c.Command = func(cmdCtx context.Context, n string, a ...string) ([]byte, error) {
		if err := cmdCtx.Err(); err != nil {
			return nil, err
		}
		if n == "/bin/launchctl" && len(a) > 0 && a[0] == "kickstart" {
			kickstarts++
			if kickstarts == 1 {
				cancel()
				return nil, cmdCtx.Err()
			}
		}
		return old(cmdCtx, n, a...)
	}

	r, err := c.Run(ctx, p)
	if err != nil || r.Phase != "rollback" {
		t.Fatalf("expected clean rollback after kickstart cancellation, got receipt=%+v err=%v", r, err)
	}
	if kickstarts != 2 {
		t.Fatalf("expected 2 kickstarts (activation + rollback), got %d", kickstarts)
	}
	h, err := hashFile(p.Binary)
	if err != nil {
		t.Fatal(err)
	}
	if h != p.PreviousSHA256 {
		t.Fatalf("expected previous binary %s restored, got %s", p.PreviousSHA256, h)
	}
	pending, err := activePending(p)
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Fatal("expected active marker to be cleared after rollback")
	}
}

func TestRunInterruptedActivationRollbackSucceedsWhenContextCanceled(t *testing.T) {
	c, p := fixture(t)
	prepare(t, p)
	if err := copyExclusive(p.Binary, filepath.Join(txDir(p), "previous")); err != nil {
		t.Fatal(err)
	}
	if err := replaceImage(c.Exe, p.Binary); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(activePath(p), p); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(filepath.Join(txDir(p), "receipt.json"), receipt(p, "applied", nil)); err != nil {
		t.Fatal(err)
	}

	old := c.Command
	c.Command = func(cmdCtx context.Context, n string, a ...string) ([]byte, error) {
		if err := cmdCtx.Err(); err != nil {
			return nil, err
		}
		return old(cmdCtx, n, a...)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	r, err := c.Run(ctx, p)
	if err != nil || r.Phase != "rollback" {
		t.Fatalf("expected interrupted activation rollback to ignore caller cancellation, got receipt=%+v err=%v", r, err)
	}
	h, err := hashFile(p.Binary)
	if err != nil {
		t.Fatal(err)
	}
	if h != p.PreviousSHA256 {
		t.Fatalf("expected previous binary %s restored, got %s", p.PreviousSHA256, h)
	}
	pending, err := activePending(p)
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Fatal("expected active marker to be cleared after rollback")
	}
}

func TestStartRemovesLaunchAgentPlistWhenBootstrapFails(t *testing.T) {
	c, p := fixture(t)
	old := c.Command
	c.Command = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		if n == "/bin/launchctl" && len(a) > 0 && a[0] == "bootstrap" {
			return nil, errors.New("bootstrap rejected")
		}
		return old(ctx, n, a...)
	}

	err := c.Start(context.Background(), p)
	if err == nil {
		t.Fatal("expected Start to fail when launchctl bootstrap fails")
	}
	plistPath := filepath.Join(c.Home, "Library", "LaunchAgents", "com.persona.manager-update."+p.RunID+".plist")
	if _, statErr := os.Lstat(plistPath); !os.IsNotExist(statErr) {
		t.Fatalf("expected watchdog plist %s to be removed on bootstrap failure, stat err=%v", plistPath, statErr)
	}
}

func TestReadDecisionRejectsSymlink(t *testing.T) {
	_, p := fixture(t)
	prepare(t, p)

	external := filepath.Join(p.Dir, "external-decision.json")
	if err := writeJSON(external, decision{
		RunID:     p.RunID,
		ManagerID: p.ManagerID,
		Decision:  "confirm",
	}); err != nil {
		t.Fatal(err)
	}
	decisionPath := filepath.Join(txDir(p), "decision.json")
	if err := os.Symlink(external, decisionPath); err != nil {
		t.Fatal(err)
	}

	got, err := readDecision(p)
	if err == nil {
		t.Fatalf("expected symlinked decision.json to be rejected, got decision=%q", got)
	}
	if !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink rejection error, got %v", err)
	}
}
