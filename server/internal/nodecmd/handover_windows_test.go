//go:build windows

package nodecmd

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/sessionhost"
	"github.com/nwverse/persona/server/internal/sessionhost/handover"
)

func TestWindowsResidentStartupPreparesDACLDirsAndDetectsHandover(t *testing.T) {
	home, err := os.MkdirTemp("", "nr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	t.Setenv("PERSONA_HOME", home)

	tr, err := node.OpenResidentTransport(t.Context(), node.DefaultLocalConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	if err := node.VerifyPrivateDirDACL(node.PrivateSocketDir(home)); err != nil {
		t.Fatalf("VerifyPrivateDirDACL(sock): %v", err)
	}
	if err := node.VerifyPrivateDirDACL(node.WindowsHandoverDir(home)); err != nil {
		t.Fatalf("VerifyPrivateDirDACL(handover): %v", err)
	}

	handoverDir := node.WindowsHandoverDir(home)
	store := handover.NewStore(handoverDir)
	if _, err := store.Write(sessionhost.Snapshot{
		Update:     "win-startup-test",
		Generation: 1,
		CreatedAt:  time.Now().UTC(),
		Entries: []sessionhost.Hosted{
			{
				Conv: "conv-1", Runtime: "codex", HostImpl: sessionhost.ImplNodeRunner,
				HostPID: 10, HostStart: "s10", ChildPID: 11, ChildStart: "s11", Phase: sessionhost.PhaseRunning,
			},
		},
	}); err != nil {
		t.Fatalf("store.Write: %v", err)
	}
	wantPipe := `\\.\pipe\persona-runtime-0123456789abcdef`
	if err := node.SaveRuntimePipeHandover(handoverDir, wantPipe); err != nil {
		t.Fatalf("SaveRuntimePipeHandover: %v", err)
	}

	var buf bytes.Buffer
	logger := log.New(&buf, "", 0)
	gotPipe := adoptWindowsHandoverStartup(home, logger)
	if gotPipe != wantPipe {
		t.Fatalf("adoptWindowsHandoverStartup pipe = %q, want %q", gotPipe, wantPipe)
	}
	if !strings.Contains(buf.String(), "windows handover snapshot ready: generation=1") {
		t.Fatalf("startup log missing handover snapshot notice:\n%s", buf.String())
	}
}
