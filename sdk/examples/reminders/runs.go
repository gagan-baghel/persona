package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// maxRunLines bounds runs.jsonl: the sample keeps the newest 500 run records so its data directory stays small even
// on a hub that fires the hourly job for months. The host keeps its own bounded run history in the database; this file
// is the sample's own evidence for the end-to-end check (#13402).
const maxRunLines = 500

// RunRecord is one JSON line of runs.jsonl: what the sample observed about one schedule.run occurrence.
//
// Job is the manifest contribution id ("stretch" or "check"); Run, Due and Attempt are the host's occurrence
// identity, due time and attempt (a durable retry repeats Run with a higher Attempt). ReceivedAt is when the runner
// entered, before the test-only slow wait; FinishedAt is after the alert handoff was attempted. NotifyMS is the
// time spent in the hub's POST /api/v1/notify call (the alert handoff number, separate from the run's own duration).
// It is a pointer so an attempted handoff that took under a millisecond still serializes `"notify_ms":0`; the key is
// omitted only when no alert was attempted. Sent and Reason are the hub's decision when an alert was attempted:
// Sent is a pointer so a false decision is written as `"sent":false`; Reason is the hub's reason, for example "muted".
type RunRecord struct {
	Job        string    `json:"job"`
	Run        string    `json:"run"`
	Due        time.Time `json:"due"`
	Attempt    int       `json:"attempt"`
	ReceivedAt time.Time `json:"received_at"`
	FinishedAt time.Time `json:"finished_at"`
	NotifyMS   *int64    `json:"notify_ms,omitempty"`
	Sent       *bool     `json:"sent,omitempty"`
	Reason     string    `json:"reason,omitempty"`
}

// RunLog is the bounded runs.jsonl in the extension's data directory.
type RunLog struct {
	mu   sync.Mutex
	path string
}

// OpenRunLog opens (or creates on first append) runs.jsonl in dir.
func OpenRunLog(dir string) *RunLog {
	return &RunLog{path: filepath.Join(dir, "runs.jsonl")}
}

// Path is the log file's location.
func (l *RunLog) Path() string { return l.path }

// Append adds one record as a JSON line, keeping at most the last maxRunLines lines. The whole file is rewritten
// through a temp file and renamed, so a reader never sees a half-written line or a truncated file.
func (l *RunLog) Append(rec RunRecord) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	lines, err := readLines(l.path)
	if err != nil {
		return err
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	lines = append(lines, line)
	if len(lines) > maxRunLines {
		lines = lines[len(lines)-maxRunLines:]
	}

	var buf bytes.Buffer
	for _, ln := range lines {
		buf.Write(ln)
		buf.WriteByte('\n')
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, l.path)
}

// Records reads every line back as a RunRecord, in file order (oldest first). A missing file is an empty log.
func (l *RunLog) Records() ([]RunRecord, error) {
	lines, err := readLines(l.path)
	if err != nil {
		return nil, err
	}
	records := make([]RunRecord, 0, len(lines))
	for _, ln := range lines {
		var rec RunRecord
		if err := json.Unmarshal(ln, &rec); err != nil {
			return nil, err
		}
		records = append(records, rec)
	}
	return records, nil
}

// readLines returns the non-empty JSON lines of path.
func readLines(path string) ([][]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var lines [][]byte
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, append([]byte(nil), line...))
		}
	}
	return lines, nil
}
