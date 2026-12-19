package update

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// FileSHA256 returns the lowercase hex SHA-256 digest of the file at path.
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// BinaryStampChanged hashes binPath and compares it with the digest stored in stampPath.
// When binPath cannot be opened or hashed, ok and changed are false.
func BinaryStampChanged(stampPath, binPath string) (sum string, changed, ok bool) {
	sum, err := FileSHA256(binPath)
	if err != nil {
		return "", false, false
	}
	old, err := os.ReadFile(stampPath)
	if err != nil {
		return sum, true, true
	}
	return sum, strings.TrimSpace(string(old)) != sum, true
}

// WriteBinaryStamp atomically records sum in stampPath when both are non-empty.
func WriteBinaryStamp(stampPath, sum string) {
	if sum == "" || stampPath == "" {
		return
	}
	dir := filepath.Dir(stampPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".stamp-*")
	if err != nil {
		return
	}
	tmpName := tmp.Name()
	if _, err := tmp.WriteString(sum + "\n"); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return
	}
	if err := os.Rename(tmpName, stampPath); err != nil {
		_ = os.Remove(tmpName)
	}
}

// InspectLinuxProcessExe reads /proc/<pid>/exe for a running Linux process.
// exe has any trailing " (deleted)" suffix stripped and deleted reports whether that suffix was present.
func InspectLinuxProcessExe(pid int) (exe string, deleted bool, info os.FileInfo, ok bool) {
	if pid <= 0 {
		return "", false, nil, false
	}
	proc := "/proc/" + strconv.Itoa(pid) + "/exe"
	link, err := os.Readlink(proc)
	if err != nil {
		return "", false, nil, false
	}
	exe, deleted = strings.CutSuffix(link, " (deleted)")
	info, _ = os.Stat(proc)
	return exe, deleted, info, true
}

// LinuxExecutableState compares an inspected Linux process executable against targetBin.
// stale is true when the running executable was deleted or replaced relative to targetBin;
// current is true when the running process is confirmed to execute the exact file at targetBin.
// Both false means inspection was inconclusive. When allowDifferentProgram is true, running a different
// non-deleted program path (not targetBin and not targetBin+".prev") is treated as inconclusive so
// callers that report program switches separately can handle it.
func LinuxExecutableState(exe string, deleted bool, procInfo os.FileInfo, targetBin string, allowDifferentProgram bool) (stale, current bool) {
	if deleted {
		return true, false
	}
	resolvedTarget := resolvedBinaryPath(targetBin)
	resolvedExe := resolvedBinaryPath(exe)
	targetInfo, targetErr := os.Stat(targetBin)
	if procInfo != nil && targetErr == nil && os.SameFile(procInfo, targetInfo) {
		return false, true
	}
	if resolvedExe != "" && resolvedTarget != "" {
		if resolvedExe == resolvedTarget && procInfo != nil && targetErr == nil {
			return true, false
		}
		if strings.TrimSuffix(resolvedExe, ".prev") == resolvedTarget {
			return true, false
		}
		if !allowDifferentProgram && isPersonaProgramPath(resolvedExe) {
			return true, false
		}
	}
	return false, false
}

// ParseLaunchdRunningPID parses `launchctl print` output and returns the job's PID when its state is
// running, along with the job's configured program path if present.
func ParseLaunchdRunningPID(printOut string) (pid int, program string) {
	active := false
	for line := range strings.SplitSeq(printOut, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " = ")
		if !ok {
			continue
		}
		switch key {
		case "state":
			active = active || value == "running"
		case "program":
			if program == "" {
				program = value
			}
		case "pid":
			if pid == 0 {
				pid, _ = strconv.Atoi(value)
			}
		}
	}
	if !active || pid <= 1 {
		return 0, program
	}
	return pid, program
}

// LaunchdExecutableState compares `/usr/sbin/lsof -a -p <pid> -d txt -F0fiDn` output for a running
// launchd job against targetBin. stale is true when the running process maps a deleted or different
// executable than targetBin; current is true when a mapped non-deleted txt entry matches targetBin's
// device and inode. Both false means inspection was inconclusive.
func LaunchdExecutableState(lsofOut, targetBin, launchdProgram string) (stale, current bool) {
	if strings.TrimSpace(lsofOut) == "" {
		return false, false
	}
	resolvedTarget := resolvedBinaryPath(targetBin)
	targetInfo, targetErr := os.Stat(targetBin)
	var targetDev, targetIno uint64
	var hasTargetDevIno bool
	if targetErr == nil {
		targetDev, targetIno, hasTargetDevIno = FileDevIno(targetInfo)
	}
	seenTxt := false
	foundStaleMatch := false
	for line := range strings.SplitSeq(lsofOut, "\n") {
		if line == "" {
			continue
		}
		var fd, rawName string
		var dev, ino uint64
		for field := range strings.SplitSeq(line, "\x00") {
			if len(field) < 2 {
				continue
			}
			switch field[0] {
			case 'f':
				fd = field[1:]
			case 'D':
				dev, _ = strconv.ParseUint(field[1:], 0, 64)
			case 'i':
				ino, _ = strconv.ParseUint(field[1:], 10, 64)
			case 'n':
				rawName = field[1:]
			}
		}
		if fd != "" && fd != "txt" {
			continue
		}
		if dev != 0 && ino != 0 {
			seenTxt = true
		}
		name, deleted := strings.CutSuffix(rawName, " (deleted)")
		if hasTargetDevIno && dev != 0 && ino != 0 && ino == targetIno && (dev == targetDev || dev == uint64(uint32(targetDev))) {
			if deleted {
				return true, false
			}
			return false, true
		}
		if name != "" {
			resolvedName := resolvedBinaryPath(name)
			if name == targetBin || (resolvedTarget != "" && (resolvedName == resolvedTarget || strings.TrimSuffix(resolvedName, ".prev") == resolvedTarget)) {
				if deleted || (hasTargetDevIno && dev != 0 && ino != 0) {
					foundStaleMatch = true
				}
			}
		}
	}
	if foundStaleMatch {
		return true, false
	}
	if seenTxt && hasTargetDevIno {
		if launchdProgram == "" || launchdProgram == targetBin || resolvedBinaryPath(launchdProgram) == resolvedTarget || isPersonaProgramPath(launchdProgram) {
			return true, false
		}
	}
	return false, false
}

func resolvedBinaryPath(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

func isPersonaProgramPath(p string) bool {
	if p == "" {
		return false
	}
	base := strings.TrimSuffix(filepath.Base(p), ".prev")
	if base == "personad" || base == legacyDaemon {
		return true
	}
	for _, name := range SplitPrograms {
		if base == name {
			return true
		}
	}
	return false
}
