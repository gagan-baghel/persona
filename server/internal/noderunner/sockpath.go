package noderunner

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/nwverse/persona/server/internal/managerconf"
)

// unixSocketSafeLen is the conservative maximum length of an AF_UNIX socket path we bind. Linux's sun_path holds
// 108 bytes and macOS's 104; staying at or below 100 leaves room for the NUL terminator and platform differences.
const unixSocketSafeLen = 100

// conventionalRoot is the directory every runner name for a data directory lives under in the standard layout:
// <dataDir>/run/runners.
func conventionalRoot(dataDir string) string {
	return filepath.Join(dataDir, "run", "runners")
}

// mirrorName is the deterministic short directory name (hash of the conventional root) used for the mirrored root.
func mirrorName(conventional string) string {
	sum := sha256.Sum256([]byte(conventional))
	return "pr-" + hex.EncodeToString(sum[:6])
}

// mirrorBases are the short private roots a mirrored runner directory may live under, in preference order:
// XDG_RUNTIME_DIR is a user-private (0700), very short Linux runtime directory and is independent of a test
// overriding HOME; the user cache directory is the cross-platform fallback. Both are per-user private locations,
// never a fixed name directly under the shared os.TempDir (which archguard TestNoFixedNamesUnderTempDir forbids).
func mirrorBases() []string {
	var bases []string
	if xdg := os.Getenv("XDG_RUNTIME_DIR"); xdg != "" {
		bases = append(bases, xdg)
	}
	if base, err := os.UserCacheDir(); err == nil && base != "" {
		bases = append(bases, base)
	}
	return bases
}

// runnerRoot keeps the conventional layout when it fits; otherwise every process uses the recorded private root.
func runnerRoot(dataDir, conv string) (string, error) {
	conventional := conventionalRoot(dataDir)
	if socketFits(conventional, conv) {
		return conventional, nil
	}
	return recordedRunnerRoot(dataDir, conv, mirrorBases(), runnerTempBase())
}

func socketFits(root, conv string) bool {
	return len(filepath.Join(root, conv+".sock.boot")) <= unixSocketSafeLen
}

func rootRecord(dataDir string) string { return filepath.Join(dataDir, "run", "runner-root") }

func recordedRoot(dataDir, conv string) string {
	path := rootRecord(dataDir)
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > int64(unixSocketSafeLen) {
		return ""
	}
	b, err := os.ReadFile(path)
	root := string(b)
	if err != nil || !filepath.IsAbs(root) || filepath.Clean(root) != root || !socketFits(root, conv) || !privateRoot(root) {
		return ""
	}
	return root
}

func recordedRunnerRoot(dataDir, conv string, bases []string, tempBase string) (string, error) {
	if root := recordedRoot(dataDir, conv); root != "" {
		return root, nil
	}
	if tempBase == "" {
		fits := false
		for _, base := range bases {
			fits = fits || socketFits(filepath.Join(base, mirrorName(conventionalRoot(dataDir))), conv)
		}
		if !fits {
			return checkedSocketRoot(conventionalRoot(dataDir), conv)
		}
	}
	run := filepath.Dir(rootRecord(dataDir))
	if err := os.MkdirAll(run, 0700); err != nil {
		return "", err
	}
	unlock, err := managerconf.LockDir(run)
	if err != nil {
		return "", err
	}
	defer unlock()
	// Another process may have published a root while this one waited for the lock.
	if root := recordedRoot(dataDir, conv); root != "" {
		return root, nil
	}
	var root string
	for _, base := range bases {
		candidate := filepath.Join(base, mirrorName(conventionalRoot(dataDir)))
		if !filepath.IsAbs(candidate) || !socketFits(candidate, conv) {
			continue
		}
		if err := os.MkdirAll(base, 0700); err != nil {
			continue
		}
		ok, err := claimMirror(candidate, privateRoot)
		if err != nil {
			return "", err
		}
		if ok {
			root = candidate
			break
		}
	}
	if root == "" && tempBase != "" {
		root, err = os.MkdirTemp(tempBase, "pr-")
		if err != nil {
			return "", err
		}
		if !socketFits(root, conv) || !privateRoot(root) {
			_ = os.Remove(root)
			root = ""
		} else {
			// A failed publication must not leave an unrecorded private directory behind.
			defer func() {
				if err != nil {
					_ = os.Remove(root)
				}
			}()
		}
	}
	if root == "" {
		return checkedSocketRoot(conventionalRoot(dataDir), conv)
	}
	err = writePrivate(rootRecord(dataDir), []byte(root))
	return root, err
}

// claimMirror makes candidate private when this call creates it and reports whether private accepts it. A directory
// this call made but cannot use is removed again, so a refused attempt leaves no unused pr-<hash> behind: on Windows
// the owner check still refuses a directory privatePath protected when new objects are owned by a group rather than
// the user, as an elevated administrator's are under the Administrators-group owner policy.
func claimMirror(candidate string, private func(string) bool) (bool, error) {
	made := os.Mkdir(candidate, 0700) == nil
	if made {
		if err := privatePath(candidate, true); err != nil {
			_ = os.Remove(candidate)
			return false, err
		}
	}
	if private(candidate) {
		return true, nil
	}
	if made {
		_ = os.Remove(candidate)
	}
	return false, nil
}

// Scans include the recorded root without creating anything, plus the pre-record layout for rolling upgrades.
func runnerRoots(dataDir string) []string {
	conventional := conventionalRoot(dataDir)
	roots := []string{conventional}
	if root := recordedRoot(dataDir, ""); root != "" {
		roots = append(roots, root)
	}
	name := mirrorName(conventional)
	for _, base := range mirrorBases() {
		root := filepath.Join(base, name)
		if privateRoot(root) {
			roots = append(roots, root)
		}
	}
	return roots
}

// ErrSocketPathTooLong: no directory a data directory can use holds a conversation's runner socket names within the
// system's limit: neither the conventional root nor an available private fallback fits. Binding one would
// only fail with a bare "invalid argument".
var ErrSocketPathTooLong = errors.New("runner socket path too long")

// maxSocketPath is the longest AF_UNIX path this system binds: sun_path less its terminating NUL, 108 bytes on Linux and
// Windows, 104 on macOS and the BSDs.
func maxSocketPath() int {
	switch runtime.GOOS {
	case "linux", "android", "windows":
		return 107
	default:
		return 103
	}
}

// CheckSocketPaths resolves a usable root before anything binds, including the node's gate socket.
func CheckSocketPaths(dataDir, conv string) error {
	_, _, err := paths(dataDir, conv)
	return err
}

func checkedSocketRoot(root, conv string) (string, error) {
	longest := filepath.Join(root, conv+".sock.boot")
	if len(longest) > maxSocketPath() {
		return "", fmt.Errorf("%w: %s is %d bytes, at most %d", ErrSocketPathTooLong, longest, len(longest), maxSocketPath())
	}
	return root, nil
}
