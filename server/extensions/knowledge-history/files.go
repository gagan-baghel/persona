package kbhistory

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The history import's files, all under the knowledge base's history/ directory (search, lists and cleanup never look
// there; docs/assistant/knowledge.md "History import"):
//
//	history/plan-<source>.json     the chats a source lists and the approval (kb_history_plan; host plan)
//	history/state/<chat id>.json   how far each chat got (history.HistoryState)
//	history/anchors-<source>.json  the owner's messages a searchable source found, by year: a snapshot line and append-only progress deltas (anchor.go)
//	history/status.json            each source's state, last call, slowdown, pause and stop, for kb_history_status
//	history/run.lock               one import at a time: a file lock and a lease with a heartbeat
//	history/STOP                   there: nothing is read until a person resumes (kb_history_resume, or deleting it)
//	history/log-YYYY-MM-DD.jsonl   one line per call: time, method, a keyed hash of the chat, duration, result
//	history/log.key                the key of those hashes (0600)
//	history/media-staging/         fetched page images kept across an aborted page's resume (#26616); bounded and
//	                               TTL-pruned, rebuildable from the source, excluded from backups like attachments/
//
// And before every run, a backup of the data directory beside it (<parent>/kb-backups/), at most three kept.

const (
	HistoryDirName  = "history"
	HistoryLockName = "run.lock"
	// LeaseStale is how old a lease's heartbeat may be before another process takes the import over: a page
	// takes seconds, a rest is waited in steps that renew it, so ten minutes without one means its process is gone.
	LeaseStale = 10 * time.Minute
)

func Dir(data string) string { return filepath.Join(data, HistoryDirName) }

// writeJSONFile writes v as JSON to path atomically (a temporary file renamed over it), 0600, its directory 0700.
func marshalJSONFile(v any) ([]byte, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func writeJSONFile(path string, v any) error {
	raw, err := marshalJSONFile(v)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, raw)
}

// writeJSONFileIfChanged writes v only when its canonical encoding differs from raw, the file contents previously
// read. It returns whether it wrote. Status updates that leave every value unchanged therefore avoid an atomic
// replace and its fsync.
func writeJSONFileIfChanged(path string, raw []byte, v any) (bool, error) {
	out, err := marshalJSONFile(v)
	if err != nil {
		return false, err
	}
	if raw != nil && bytes.Equal(raw, out) {
		return false, nil
	}
	if err := writeFileAtomic(path, out); err != nil {
		return false, err
	}
	return true, nil
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(0o600)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// readJSONFile reads path into v; false when there is no such file.
func readJSONFile(path string, v any) (bool, error) {
	_, ok, err := readJSONFileRaw(path, v)
	return ok, err
}

// readJSONFileRaw also returns the untouched bytes, so a read-modify-write cycle can skip an unchanged write.
func readJSONFileRaw(path string, v any) (raw []byte, ok bool, err error) {
	raw, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return nil, false, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return raw, true, nil
}

// ---- the lock ----

// historyLease is what run.lock says while an import holds it. No host name: the process and a random instance id.
type historyLease struct {
	PID       int       `json:"pid"`
	Instance  string    `json:"instance"`
	Source    string    `json:"source,omitempty"`
	StartedAt time.Time `json:"started_at"`
	Heartbeat time.Time `json:"heartbeat"`
}

var (
	errHistoryLocked = errors.New("another process holds the history import's lock")
	errHistoryLeased = errors.New("another process's lease on the history import is still fresh")
)

// historyLock is run.lock held: the file lock (flock) and the lease written in it.
type historyLock struct {
	f     *os.File
	lease historyLease
}

// lockHistory takes run.lock for instance: not while another process has the file locked, nor while another
// instance's lease is fresh (a file system without working locks); a stale one is taken over, and tookOver says so
// (with the lease it replaced) for the log.
func lockHistory(data, instance string, now time.Time) (l *historyLock, tookOver *historyLease, err error) {
	path := filepath.Join(Dir(data), HistoryLockName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, nil, err
	}
	ok, err := tryLockFile(f)
	if err != nil || !ok {
		f.Close()
		if err == nil {
			err = errHistoryLocked
		}
		return nil, nil, err
	}
	var old historyLease
	if raw, _ := io.ReadAll(f); len(strings.TrimSpace(string(raw))) > 0 && json.Unmarshal(raw, &old) == nil &&
		old.Instance != "" && old.Instance != instance {
		if now.Sub(old.Heartbeat) < LeaseStale {
			unlockFile(f)
			f.Close()
			return nil, nil, errHistoryLeased
		}
		tookOver = &old
	}
	l = &historyLock{f: f, lease: historyLease{PID: os.Getpid(), Instance: instance, StartedAt: now.UTC(), Heartbeat: now.UTC()}}
	if err := l.write(); err != nil {
		l.release()
		return nil, nil, err
	}
	return l, tookOver, nil
}

func (l *historyLock) write() error {
	raw, _ := json.Marshal(l.lease)
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.WriteAt(append(raw, '\n'), 0); err != nil {
		return err
	}
	return l.f.Sync()
}

// beat renews the heartbeat (and says which source runs).
func (l *historyLock) beat(now time.Time, source string) error {
	l.lease.Heartbeat, l.lease.Source = now.UTC(), source
	return l.write()
}

// release empties the lease and lets the lock go.
func (l *historyLock) release() {
	_ = l.f.Truncate(0)
	unlockFile(l.f)
	l.f.Close()
}

// readLease is the lease in run.lock, for the status (false: none).
func readLease(data string) (historyLease, bool) {
	var l historyLease
	raw, err := os.ReadFile(filepath.Join(Dir(data), HistoryLockName))
	if err != nil || json.Unmarshal(raw, &l) != nil || l.Instance == "" {
		return historyLease{}, false
	}
	return l, true
}

// ---- the log ----

// logLine is one line of log-YYYY-MM-DD.jsonl: a call (Method) or an event (Event). Never a message's text,
// a chat's name or its id: Chat is a keyed hash of the id.
type logLine struct {
	Track       string    `json:"track,omitempty"`
	At          time.Time `json:"at"`
	Source      string    `json:"source,omitempty"`
	Method      string    `json:"method,omitempty"`
	Chat        string    `json:"chat,omitempty"`
	MS          int64     `json:"ms,omitempty"`
	Result      string    `json:"result,omitempty"` // ok, paced, unreadable, or the error's code
	N           int       `json:"n,omitempty"`      // messages (or anchors) it answered
	New         int       `json:"new,omitempty"`
	Upgraded    int       `json:"upgraded,omitempty"`
	CursorBytes int       `json:"cursor_bytes,omitempty"`
	Pace        string    `json:"pace,omitempty"`  // retry_after=<ms>, stop
	Event       string    `json:"event,omitempty"` // start, backup, takeover, slow, rest, pause, stop, done, end, resume
	// The event's reason: its code and arguments, never its text (historyReason.logged).
	historyReason
}

// appendLog appends l to the log of its day (in zone).
func appendLog(data string, zone *time.Location, l logLine) error {
	if zone == nil {
		zone = time.UTC
	}
	l.At = l.At.UTC()
	l.historyReason = l.historyReason.logged()
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	dir := Dir(data)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "log-"+l.At.In(zone).Format("2006-01-02")+".jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(raw, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// logKey is the key the log hashes chat ids with, made once (32 random bytes, 0600).
func logKey(data string) ([]byte, error) {
	path := filepath.Join(Dir(data), "log.key")
	if raw, err := os.ReadFile(path); err == nil && len(raw) >= 32 {
		return raw, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := writeFileAtomic(path, key); err != nil {
		return nil, err
	}
	return key, nil
}

// historyHash is the log's name for a chat: the first 12 hex digits of HMAC-SHA256(key, source/chat).
func historyHash(key []byte, source, chat string) string {
	if chat == "" {
		return ""
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(source + "/" + chat))
	return hex.EncodeToString(m.Sum(nil))[:12]
}

// ---- backups ----
