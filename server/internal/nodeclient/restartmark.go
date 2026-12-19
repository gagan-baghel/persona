package nodeclient

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// The restart mark (docs/operations/node-update.md "Socket handover"): where a resident node restarts as a new process
// instead of an exec that keeps its sockets (Windows, whose supervisor starts the new program; a startup rollback to an
// image that cannot take them), it writes node-restarting beside the socket just before it exits, and the next node
// removes it as soon as it listens. A hook whose very first dial finds no node while a fresh mark is there tries again
// for a few seconds instead of handing its dialog straight back to the terminal.

const restartMarkFile = "node-restarting"

// RestartMarkTTL is how long a mark counts: one older than this is a node that never came back, not a restart.
var RestartMarkTTL = 30 * time.Second

// RestartRetryWait bounds the retries of a first dial that found no node while a mark was fresh; RestartRetry spaces
// them.
var (
	RestartRetryWait = 5 * time.Second
	RestartRetry     = 250 * time.Millisecond
)

// RestartMarkPath is where the mark lives in the node data directory, staying stable across
// Windows socket subdirectory isolation so N and N-1 binaries share the same restart marker.
func RestartMarkPath() string { return filepath.Join(DataDir(), restartMarkFile) }

// WriteRestartMark says the node is restarting now. The time is in the file and its modification time; either says.
func WriteRestartMark(now time.Time) error {
	path := RestartMarkPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(now.UnixMilli(), 10)+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ClearRestartMark removes the mark: the node listens again.
func ClearRestartMark() { _ = os.Remove(RestartMarkPath()) }

// RestartMarkFresh says whether a mark written less than RestartMarkTTL before now is there.
func RestartMarkFresh(now time.Time) bool {
	fi, err := os.Stat(RestartMarkPath())
	if err != nil {
		return false
	}
	age := now.Sub(fi.ModTime())
	return age < RestartMarkTTL && age > -RestartMarkTTL // a clock step back still reads as recent
}

// dialThroughRestart is a first dial: when it finds no node while a restart mark is fresh, it dials again until the node
// answers, the mark goes or grows old, RestartRetryWait passes or ctx ends. Without a mark it is one dial, as before.
func dialThroughRestart(ctx context.Context, dial Dialer, req Request) ([]byte, error) {
	line, err := dial(ctx, req)
	if !errors.Is(err, ErrNoNode) || !RestartMarkFresh(time.Now()) {
		return line, err
	}
	until := time.Now().Add(RestartRetryWait)
	for errors.Is(err, ErrNoNode) && time.Now().Before(until) {
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(RestartRetry):
		}
		line, err = dial(ctx, req)
		if errors.Is(err, ErrNoNode) && !RestartMarkFresh(time.Now()) {
			// The mark went: a node listens now (and said it cannot serve this), or it never came back.
			line, err = dial(ctx, req)
			break
		}
	}
	return line, err
}
