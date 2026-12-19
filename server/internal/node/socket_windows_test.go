//go:build windows

package node

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/nodeclient"
)

func TestPrivateSocketDirEnforcesUserAndSystemProtectedDACL(t *testing.T) {
	root := readonlySocketTestDir(t)
	sockDir := PrivateSocketDir(root)
	if err := EnsurePrivateDir(sockDir); err != nil {
		t.Fatalf("EnsurePrivateDir: %v", err)
	}
	if err := VerifyPrivateDirDACL(sockDir); err != nil {
		t.Fatalf("VerifyPrivateDirDACL: %v", err)
	}

	// Bind an AF_UNIX socket inside the protected subdirectory and verify round-trip traffic
	// plus clean rebuild after shutdown (matching the shutdown preflight case).
	sockPath := PrivateSocketPath(root, "node.sock")
	ln, err := ListenPrivateUnixSocket(sockPath)
	if err != nil {
		t.Fatalf("ListenPrivateUnixSocket: %v", err)
	}
	if err := VerifyPrivateSocketDACL(sockPath); err != nil {
		_ = ln.Close()
		t.Fatalf("VerifyPrivateSocketDACL: %v", err)
	}

	done := make(chan error, 1)
	go func() {
		c, aerr := ln.Accept()
		if aerr != nil {
			done <- aerr
			return
		}
		defer c.Close()
		buf := make([]byte, 32)
		n, rerr := c.Read(buf)
		if rerr != nil && rerr != io.EOF {
			done <- rerr
			return
		}
		_, werr := c.Write(append([]byte("ECHO:"), buf[:n]...))
		done <- werr
	}()

	conn, err := net.DialTimeout("unix", sockPath, 2*time.Second)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("dial AF_UNIX socket: %v", err)
	}
	if _, err := conn.Write([]byte("hello-dacl")); err != nil {
		_ = conn.Close()
		_ = ln.Close()
		t.Fatal(err)
	}
	reply := make([]byte, 32)
	n, err := conn.Read(reply)
	_ = conn.Close()
	if err != nil && err != io.EOF {
		_ = ln.Close()
		t.Fatal(err)
	}
	if got := string(reply[:n]); got != "ECHO:hello-dacl" {
		_ = ln.Close()
		t.Fatalf("echo = %q, want ECHO:hello-dacl", got)
	}
	if err := <-done; err != nil {
		_ = ln.Close()
		t.Fatalf("server handler: %v", err)
	}

	// Close the outgoing listener (leaving the socket file as SetUnlinkOnClose(false) does)
	// and verify a replacement node cleanly removes the stale file and rebinds on Spawn handover.
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	ln2, err := ListenPrivateUnixSocket(sockPath)
	if err != nil {
		t.Fatalf("rebuild ListenPrivateUnixSocket after close: %v", err)
	}
	defer ln2.Close()
	if err := VerifyPrivateSocketDACL(sockPath); err != nil {
		t.Fatalf("VerifyPrivateSocketDACL after rebuild: %v", err)
	}
}

func TestVerifyPrivateDirRejectsBroadInheritedDACL(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "broad")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// Grant Authenticated Users (AU) modify access — simulating CodexSandboxUsers inheritance.
	broadSD, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;" + u.User.Sid.String() + ")(A;OICI;FA;;;SY)(A;OICI;0x1301bf;;;AU)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := broadSD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if err := VerifyPrivateDirDACL(dir); err == nil || !strings.Contains(err.Error(), "disallowed account SID") {
		t.Fatalf("VerifyPrivateDirDACL on broad dir = %v, want disallowed account SID error", err)
	}
	// EnsurePrivateDir heals the directory by replacing its DACL with user + SYSTEM only.
	if err := EnsurePrivateDir(dir); err != nil {
		t.Fatalf("EnsurePrivateDir heal: %v", err)
	}
	if err := VerifyPrivateDirDACL(dir); err != nil {
		t.Fatalf("VerifyPrivateDirDACL after heal: %v", err)
	}
}

func TestVerifyDACLSIDsRules(t *testing.T) {
	allowed := map[string]bool{
		"S-1-5-21-1-2-3-1001": true,
		"SY":                  true,
		"S-1-5-18":            true,
	}
	if err := verifyDACLSIDs("D:P(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;SY)", allowed, true); err != nil {
		t.Fatalf("valid protected dir SDDL rejected: %v", err)
	}
	if err := verifyDACLSIDs("D:AI(A;ID;FA;;;S-1-5-21-1-2-3-1001)(A;ID;FA;;;SY)", allowed, false); err != nil {
		t.Fatalf("valid inherited socket file SDDL rejected: %v", err)
	}
	for _, tc := range []struct {
		name      string
		sddl      string
		protected bool
	}{
		{"unprotected_dir", "D:AI(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;SY)", true},
		{"sandbox_group_sid", "D:P(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;SY)(A;OICI;0x1301bf;;;S-1-5-21-9-9-9-2000)", true},
		{"authenticated_users", "D:AI(A;ID;FA;;;S-1-5-21-1-2-3-1001)(A;ID;FA;;;AU)", false},
		{"administrators", "D:P(A;OICI;FA;;;S-1-5-21-1-2-3-1001)(A;OICI;FA;;;BA)", true},
		{"deny_ace", "D:P(D;;FA;;;S-1-5-21-1-2-3-1001)", true},
		{"no_dacl", "O:SYG:SY", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := verifyDACLSIDs(tc.sddl, allowed, tc.protected); err == nil {
				t.Fatalf("verifyDACLSIDs(%q) = nil, want error", tc.sddl)
			}
		})
	}
}

func TestResidentUsesIsolatedWindowsSocketWithProtectedDACL(t *testing.T) {
	dir, err := os.MkdirTemp("", "node-win-sock-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("PERSONA_HOME", dir)

	wantSock := filepath.Join(dir, "run", "sock", "node.sock")
	if got := nodeclient.SocketPath(); got != wantSock {
		t.Fatalf("nodeclient.SocketPath() = %q, want %q", got, wantSock)
	}

	ctx := t.Context()
	config := DefaultLocalConfig()
	tr, err := OpenResidentTransport(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	rh := NewRuntimeHost("test", config.DataDir, config.RuntimePath)
	_, stop := tr.sockets.startLocal(ctx, config, rh, newStandby(nil, t.Logf), t.Logf)
	defer stop()
	if tr.sockets.binding(wantSock) == nil {
		t.Fatal("the resident did not bind the isolated endpoint")
	}
	if err := VerifyPrivateDirDACL(filepath.Dir(wantSock)); err != nil {
		t.Fatalf("VerifyPrivateDirDACL: %v", err)
	}
	if err := VerifyPrivateSocketDACL(wantSock); err != nil {
		t.Fatalf("VerifyPrivateSocketDACL: %v", err)
	}
}

func TestPrivateDACLResolvesAliasesWithoutExpandingAllowedPrincipals(t *testing.T) {
	sd, err := windows.SecurityDescriptorFromString("O:LA")
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{owner.String(): true, "S-1-5-18": true}
	if err := verifyDACLSIDs("D:P(A;;FA;;;LA)(A;;FA;;;SY)", allowed, true); err != nil {
		t.Fatalf("canonical aliases of allowed principals were rejected: %v", err)
	}
	for _, trustee := range []string{"BA", "BU", "WD", "S-1-5-21-1-2-3-9999"} {
		if err := verifyDACLSIDs("D:P(A;;FA;;;"+trustee+")", allowed, true); err == nil {
			t.Fatalf("foreign principal alias %q was admitted", trustee)
		}
	}
}
