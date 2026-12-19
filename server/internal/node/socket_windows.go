//go:build windows

package node

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"

	"github.com/nwverse/persona/server/internal/osproc"
)

// PrivateSocketDir is the DACL-isolated subdirectory under dataDir where Windows AF_UNIX sockets
// are placed so they never inherit broader parent directory ACEs such as CodexSandboxUsers:(I)(M).
// It lives inside run/, which is already registered in docs/operations/runtime-layout.md.
func PrivateSocketDir(dataDir string) string {
	return filepath.Join(dataDir, "run", "sock")
}

// WindowsHandoverDir is the DACL-isolated directory holding persona.handover/v2 snapshots and
// Windows Spawn handover coordination records under dataDir/run/handover.
func WindowsHandoverDir(dataDir string) string {
	return filepath.Join(dataDir, "run", "handover")
}

// PrivateSocketPath returns the full path of socket name inside PrivateSocketDir(dataDir).
func PrivateSocketPath(dataDir, name string) string {
	return filepath.Join(PrivateSocketDir(dataDir), name)
}

// PrivateDirSDDL returns a protected Windows DACL granting inheritable full access (OI)(CI)(FA)
// exclusively to the current process's user account and NT AUTHORITY\SYSTEM.
func PrivateDirSDDL() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("current user token: %w", err)
	}
	return "D:P(A;OICI;FA;;;" + u.User.Sid.String() + ")(A;OICI;FA;;;SY)", nil
}

// EnsurePrivateDir creates dir (refusing symlinks/reparse points), applies a protected DACL that
// grants access exclusively to the current user and SYSTEM (stripping inherited ACEs such as
// CodexSandboxUsers), and verifies the applied DACL before returning.
func EnsurePrivateDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return errors.New("private directory path is empty")
	}
	if st, err := os.Lstat(dir); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("private directory %s must not be a symlink", dir)
		}
		if !st.IsDir() {
			return fmt.Errorf("private directory %s exists and is not a directory", dir)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	sddl, err := PrivateDirSDDL()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return fmt.Errorf("parse private directory SDDL: %w", err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("extract private directory DACL: %w", err)
	}
	if err := windows.SetNamedSecurityInfo(
		dir,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil,
		nil,
		acl,
		nil,
	); err != nil {
		return fmt.Errorf("protect private directory %s: %w", dir, err)
	}
	return VerifyPrivateDirDACL(dir)
}

// VerifyPrivateDirDACL fails closed unless dir has a protected DACL (SE_DACL_PROTECTED) whose
// ACEs allow only the current user SID and SYSTEM.
func VerifyPrivateDirDACL(dir string) error {
	sd, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read DACL for %s: %w", dir, err)
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read security descriptor control for %s: %w", dir, err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("directory %s still inherits parent DACL", dir)
	}
	allowed, err := currentUserAndSystemSIDs()
	if err != nil {
		return err
	}
	return verifyDACLSIDs(sd.String(), allowed, true)
}

// VerifyPrivateSocketDACL fails closed if path's DACL grants access to any account other than the
// current user and SYSTEM. A socket file created inside a protected PrivateSocketDir inherits
// exclusively those two ACEs with zero bind-to-DACL TOCTOU window.
func VerifyPrivateSocketDACL(path string) error {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read socket DACL for %s: %w", path, err)
	}
	allowed, err := currentUserAndSystemSIDs()
	if err != nil {
		return err
	}
	return verifyDACLSIDs(sd.String(), allowed, false)
}

// PrepareWindowsSocketDirs prepares and verifies both the isolated socket directory (run/sock)
// and the handover snapshot directory (run/handover) before the Windows resident node binds any
// AF_UNIX socket or reads/writes handover state.
func PrepareWindowsSocketDirs(dataDir string) error {
	if err := EnsurePrivateDir(PrivateSocketDir(dataDir)); err != nil {
		return fmt.Errorf("prepare private socket directory: %w", err)
	}
	if err := EnsurePrivateDir(WindowsHandoverDir(dataDir)); err != nil {
		return fmt.Errorf("prepare handover directory: %w", err)
	}
	return nil
}

// prepareNodeSocketDir creates and locks the parent directory of node.sock on Windows with a
// protected current-user + SYSTEM DACL BEFORE bind() so there is zero bind-to-DACL TOCTOU window.
func prepareNodeSocketDir(path string) error {
	return EnsurePrivateDir(filepath.Dir(path))
}

// verifyNodeSocketDACL fails closed if a newly bound Windows node.sock exposes any ACE outside
// the current user and SYSTEM.
func verifyNodeSocketDACL(path string) error {
	return VerifyPrivateSocketDACL(path)
}

// ListenPrivateUnixSocket creates and locks the parent directory DACL before binding an AF_UNIX
// listener at path, cleans any stale non-live socket file, and verifies the resulting socket's
// DACL fails closed against foreign ACEs.
func ListenPrivateUnixSocket(path string) (*osproc.UnixListener, error) {
	if err := EnsurePrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if err := removeStaleUnixSocket(path); err != nil {
		return nil, err
	}
	raw, err := osproc.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	ul := raw.(*osproc.UnixListener)
	ul.SetUnlinkOnClose(false)
	if err := VerifyPrivateSocketDACL(path); err != nil {
		_ = ul.Close()
		_ = os.Remove(path)
		return nil, err
	}
	return ul, nil
}

func connectionRefused(err error) bool { return errors.Is(err, windows.WSAECONNREFUSED) }

func prepareResidentSocketDirs(dataDir string) error { return PrepareWindowsSocketDirs(dataDir) }

func sweepLegacyResidentSocket(ctx context.Context, config LocalConfig) {
	sweepResidentSockets(ctx, filepath.Join(config.DataDir, "node.sock"))
}

// The resident calls this with the run lock held and the listeners closed.
func sweepResidentSockets(ctx context.Context, paths ...string) {
	for _, path := range paths {
		fi, err := socketEntry(path)
		if err == nil && fi != nil {
			if err = probeSocket(ctx, path, nil); err == nil {
				err = removeSocketEntry(path, fi)
			}
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "node: clean socket %s: %v\n", path, err)
		}
	}
}

func (t *ResidentTransport) PrepareSpawnClose() {
	if t != nil {
		config := t.config
		t.sockets.close(func() {
			sweepResidentSockets(context.Background(), config.AttachPath, config.HookPath, config.RuntimePath)
			sweepLegacyResidentSocket(context.Background(), config)
		})
	}
}

func removeStaleUnixSocket(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if c, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		_ = c.Close()
		return fmt.Errorf("socket %s is already served by a live process", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func currentUserAndSystemSIDs() (map[string]bool, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("current user token: %w", err)
	}
	return map[string]bool{
		u.User.Sid.String(): true,
		"SY":                true,
		"S-1-5-18":          true, // NT AUTHORITY\SYSTEM canonical SID form
	}, nil
}

// verifyDACLSIDs validates the D: section of an SDDL string: it requires at least one Allow ACE,
// forbids every non-Allow ACE, optionally requires the P (protected) flag, and fails closed if any
// ACE references a SID outside allowedSIDs.
func verifyDACLSIDs(sddl string, allowedSIDs map[string]bool, requireProtected bool) error {
	idx := strings.Index(sddl, "D:")
	if idx < 0 {
		return fmt.Errorf("security descriptor %q contains no DACL", sddl)
	}
	rest := sddl[idx+2:]
	// Stop before any trailing SDDL section (O:, G:, S:).
	for _, marker := range []string{"O:", "G:", "S:"} {
		if cut := strings.Index(rest, marker); cut >= 0 {
			rest = rest[:cut]
		}
	}
	firstACE := strings.IndexByte(rest, '(')
	if firstACE < 0 {
		return fmt.Errorf("DACL %q contains no ACEs", sddl)
	}
	flags := rest[:firstACE]
	if requireProtected && !strings.ContainsRune(flags, 'P') {
		return fmt.Errorf("DACL %q is not protected against inheritance", sddl)
	}
	aces := rest[firstACE:]
	count := 0
	for len(aces) > 0 {
		if aces[0] != '(' {
			return fmt.Errorf("malformed ACE list in DACL %q", sddl)
		}
		end := strings.IndexByte(aces, ')')
		if end < 0 {
			return fmt.Errorf("unterminated ACE in DACL %q", sddl)
		}
		body := aces[1:end]
		parts := strings.Split(body, ";")
		if len(parts) != 6 {
			return fmt.Errorf("malformed ACE %q in DACL %q", body, sddl)
		}
		aceType, sid := parts[0], parts[5]
		if aceType != "A" {
			return fmt.Errorf("unexpected non-allow ACE %q in DACL %q", body, sddl)
		}
		allowed := allowedSIDs[sid]
		if !allowed {
			// Windows can abbreviate the current user's SID as LA. Resolve
			// aliases to their actual principal before comparing the allowlist.
			if resolved, err := windows.SecurityDescriptorFromString("O:" + sid); err == nil {
				owner, _, err := resolved.Owner()
				allowed = err == nil && owner != nil && allowedSIDs[owner.String()]
			}
		}
		if !allowed {
			return fmt.Errorf("disallowed account SID %q in DACL %q", sid, sddl)
		}
		count++
		aces = aces[end+1:]
	}
	if count == 0 {
		return fmt.Errorf("DACL %q contains zero allow ACEs", sddl)
	}
	return nil
}
