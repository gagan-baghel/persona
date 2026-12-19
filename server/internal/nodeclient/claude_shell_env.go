package nodeclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const assistantShellPATHMarker = "# Persona managed command path, after the Claude shell snapshot."

// persistAssistantShellPATH runs only in the managed Assistant's SessionStart hook.
// Claude sources its hook env file after restoring the Bash shell snapshot.
// Persist only the directory for command gates and connectors.
//
// Claude runs this hook on every resume, and older versions appended the block on
// each run. The file becomes part of every Bash command's argv, so unbounded copies
// eventually make the session fail with E2BIG. Keep exactly one block for this bin
// directory, preserve every other byte, and serialize concurrent hook runs with a
// lock file that survives atomic replacement of the env file itself.
func persistAssistantShellPATH(input []byte, getenv func(string) string) error {
	var event struct {
		Event string `json:"hook_event_name"`
	}
	if json.Unmarshal(input, &event) != nil || event.Event != "SessionStart" || runtime.GOOS == "windows" || getenv("PERSONA_ASSISTANT") != "1" {
		return nil
	}
	bin, envFile := getenv("PERSONA_ASSISTANT_BIN"), getenv("CLAUDE_ENV_FILE")
	if bin == "" || envFile == "" {
		return nil
	}
	if !filepath.IsAbs(bin) || !filepath.IsAbs(envFile) {
		return errors.New("managed Assistant shell environment is unavailable")
	}
	block := assistantShellPATHBlock(bin)

	// Fast path for the normal case: one block already present. It needs no lock
	// and no directory write, so a read-only directory with a usable env file keeps working.
	if info, existing, err := readAssistantShellEnv(envFile); err != nil {
		return err
	} else if info != nil {
		if merged, found := mergeAssistantShellPATH(existing, block); found && bytes.Equal(existing, merged) {
			return nil
		}
	}

	unlock, err := lockAssistantShellEnv(envFile + ".persona.lock")
	if err != nil {
		return err
	}
	defer unlock()

	// Re-read under the lock: another hook may have appended or replaced the file
	// after the fast-path read.
	info, existing, err := readAssistantShellEnv(envFile)
	if err != nil {
		return err
	}
	merged, found := mergeAssistantShellPATH(existing, block)
	if !found {
		merged = append(existing, block...)
	}
	if info != nil && bytes.Equal(existing, merged) {
		return nil
	}
	mode := os.FileMode(0o600)
	if info != nil {
		mode = info.Mode().Perm()
	}
	return replaceSessionShellEnv(envFile, mode, merged)
}

// readAssistantShellEnv returns nil info when the file does not exist. A symlink,
// directory or other non-regular entry is refused rather than followed or replaced.
func readAssistantShellEnv(path string) (os.FileInfo, []byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, errors.New("session environment is not a regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	return info, data, nil
}

func assistantShellPATHBlock(bin string) []byte {
	quoted := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
	return []byte("\n" + assistantShellPATHMarker + "\n" +
		"if [ \"${PATH%%:*}\" != " + quoted + " ]; then\n" +
		"  export PATH=" + quoted + "${PATH:+:\"$PATH\"}\n" +
		"fi\n")
}

// mergeAssistantShellPATH keeps the first exact copy of block and drops later ones,
// copying all other bytes through unchanged. found reports whether a copy was present.
func mergeAssistantShellPATH(existing, block []byte) (merged []byte, found bool) {
	merged = make([]byte, 0, len(existing))
	pos := 0
	for {
		i := bytes.Index(existing[pos:], block)
		if i < 0 {
			merged = append(merged, existing[pos:]...)
			return merged, found
		}
		start := pos + i
		merged = append(merged, existing[pos:start]...)
		if !found {
			merged = append(merged, block...)
			found = true
		}
		pos = start + len(block)
	}
}

// replaceSessionShellEnv atomically replaces the env file in its own directory so a
// partially written script is never observed. The lock file is separate because the
// env file's inode changes on every replacement.
func replaceSessionShellEnv(path string, mode os.FileMode, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".persona-shell-env-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(mode); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
