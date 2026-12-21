package claudeplugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// Files in the data directory. claude-plugin.json is the computer's choices and what the node did (written by whoever
// checks, under claude-plugin.lock); claude-plugin.status.json the last check's result, which `persona-link status`
// reads without running anything and the resident node passes on to the hub when a command changed it.
const (
	ChoicesFile = "claude-plugin.json"
	StatusFile  = "claude-plugin.status.json"
	lockName    = "claude-plugin.lock"
)

// choices is claude-plugin.json.
type choices struct {
	// Auto: install and update the plugin by itself. Absent: the platform's default (Manager.DefaultAuto).
	Auto *bool `json:"auto,omitempty"`
	// Dirs is what the node knows of each config directory, by its real path.
	Dirs map[string]dirRecord `json:"dirs,omitempty"`
}

// dirRecord is the node's part in one config directory.
type dirRecord struct {
	// Installed: the node installed the plugin here and has not seen it removed since. Seen gone, it was removed
	// outside Persona: that is an opt-out, not a reason to install it again.
	Installed bool `json:"installed,omitempty"`
	// OptedOut: proto.ClaudePluginOptedOutDisabled | …Uninstalled, "" none.
	OptedOut string    `json:"opted_out,omitempty"`
	At       time.Time `json:"at,omitzero"`
}

func (c choices) auto(def bool) bool {
	if c.Auto == nil {
		return def
	}
	return *c.Auto
}

func (c *choices) setAuto(on bool) { c.Auto = &on }

// readChoices reads claude-plugin.json; a missing or unreadable one is the defaults (an unreadable one is logged by
// the caller and written over by the next change).
func readChoices(dir string) (choices, error) {
	var c choices
	b, err := readFile(filepath.Join(dir, ChoicesFile))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	if err != nil {
		return choices{}, err
	}
	return c, nil
}

func writeChoices(dir string, c choices) error { return writeJSON(filepath.Join(dir, ChoicesFile), c) }

// ReadStatus is the last check's result as claude-plugin.status.json keeps it (dir: the data directory).
func ReadStatus(dir string) (*proto.ClaudePlugin, error) {
	b, err := readFile(filepath.Join(dir, StatusFile))
	if err != nil {
		return nil, err
	}
	var st proto.ClaudePlugin
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func writeStatus(dir string, st proto.ClaudePlugin) error {
	return writeJSON(filepath.Join(dir, StatusFile), st)
}

// writeJSON writes v to path whole or not at all (a temporary file renamed over it).
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'), 0o600)
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if perm != 0o600 {
		if err := f.Chmod(perm); err != nil {
			_ = f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := retryBusy(replaceTries, func() error { return replaceFile(tmp, path) }); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// The files here are replaced whole (writeFileAtomic) while others read them without claude-plugin.lock: the resident
// node's keeper, a node that is not resident, the doctor, `persona-link status`. A rename replaces a file under its
// readers, who keep the one they opened (replaceFile and readShared make Windows do the same, replace_windows.go). A
// handle that does not allow that (busy: on Windows, another program's, such as a reader that is not this package's or
// a virus scanner looking at a file just written) is waited for.

// replaceTries bounds a replace's tries: with pauseBusy's waits, about 30 s in all before the error is returned. On a
// loaded Windows machine with real-time scanning, files just written stayed busy for over 20 s; only checks and commands
// write here, and they can wait.
const replaceTries = 128

// readTries bounds a read's tries: about 0.5 s. A read only meets another program holding the file to itself, and the
// node's answers (node.info) and its start should not wait long for that.
const readTries = 10

// pauseBusy waits before try (1-based) of a busy file: 1 ms, doubling up to 250 ms. Tests replace it.
var pauseBusy = func(try int) { time.Sleep(min(time.Millisecond<<min(try-1, 8), 250*time.Millisecond)) }

// retryBusy runs op until it succeeds, fails for another reason than a busy file, or tries are spent.
func retryBusy(tries int, op func() error) error {
	err := op()
	for try := 1; err != nil && busy(err) && try < tries; try++ {
		pauseBusy(try)
		err = op()
	}
	return err
}

// readFile reads a file writeFileAtomic replaces (readShared, through retryBusy).
func readFile(path string) ([]byte, error) {
	var b []byte
	err := retryBusy(readTries, func() (err error) {
		b, err = readShared(path)
		return err
	})
	return b, err
}
