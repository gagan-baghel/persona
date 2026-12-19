package noderunner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/noderunner/runnerproto"
)

var ErrReplayGap = errors.New("runner replay cursor outside retained output")

type segment struct {
	path        string
	first, last uint64
	size        int64
}

// journal is bounded on disk and in memory. Whole oldest segments are evicted;
// a cursor older than retention fails explicitly, never silently skips output.
type journal struct {
	mu           sync.Mutex
	dir          string
	limit, bytes int64
	seq          uint64
	segments     []segment
	ring         []runnerproto.Event
	wake         chan struct{}
	ended        bool
	exitError    string
}

func newJournal(dir string, limit int64) (*journal, error) {
	if err := os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	if err := privatePath(dir, true); err != nil {
		os.Remove(dir)
		return nil, err
	}
	return &journal{dir: dir, limit: limit, wake: make(chan struct{})}, nil
}
func (j *journal) notify() { close(j.wake); j.wake = make(chan struct{}) }
func (j *journal) append(stream string, data []byte) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	e := runnerproto.Event{Type: runnerproto.EventOutput, Seq: j.seq + 1, Stream: stream, Data: append([]byte(nil), data...)}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if int64(len(b)) > j.limit {
		return errors.New("runner output exceeds journal limit")
	}
	// Evict before writing, so even transient disk usage stays within the cap.
	for j.bytes+int64(len(b)) > j.limit && len(j.segments) > 0 {
		old := j.segments[0]
		if err := os.Remove(old.path); err != nil {
			return err
		}
		j.bytes -= old.size
		j.segments = j.segments[1:]
	}
	if len(j.segments) == 0 || j.segments[len(j.segments)-1].size+int64(len(b)) > 1<<20 {
		j.segments = append(j.segments, segment{path: filepath.Join(j.dir, fmt.Sprintf("%020d.jsonl", e.Seq)), first: e.Seq})
	}
	s := &j.segments[len(j.segments)-1]
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	cerr := f.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	s.last = e.Seq
	s.size += int64(len(b))
	j.bytes += int64(len(b))
	j.seq = e.Seq
	j.ring = append(j.ring, e)
	// Bound memory by bytes as well as count (large CLI lines are valid).
	n := 0
	for i := len(j.ring) - 1; i >= 0; i-- {
		n += len(j.ring[i].Data)
		if len(j.ring)-i > 256 || n > 1<<20 {
			clear(j.ring[:i+1])
			j.ring = j.ring[i+1:]
			break
		}
	}
	j.notify()
	return nil
}

// read returns a bounded batch and the generation to wait on. Both are captured
// under the same lock as append, closing the replay-to-live subscription race.
func (j *journal) read(after uint64) ([]runnerproto.Event, <-chan struct{}, bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if after > j.seq || len(j.segments) > 0 && after+1 < j.segments[0].first {
		return nil, nil, false, ErrReplayGap
	}
	var out []runnerproto.Event
	if len(j.ring) > 0 && after+1 >= j.ring[0].Seq {
		for _, e := range j.ring {
			if e.Seq > after {
				out = append(out, e)
			}
		}
	} else {
		size := 0
		for _, s := range j.segments {
			if s.last <= after {
				continue
			}
			f, err := os.Open(s.path)
			if err != nil {
				return nil, nil, false, err
			}
			sc := bufio.NewScanner(f)
			sc.Buffer(make([]byte, 4096), maxFrame)
			for sc.Scan() {
				var e runnerproto.Event
				if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
					f.Close()
					return nil, nil, false, err
				}
				if e.Seq > after {
					out = append(out, e)
					size += len(e.Data)
					if size >= 1<<20 {
						break
					}
				}
			}
			err = sc.Err()
			f.Close()
			if err != nil {
				return nil, nil, false, err
			}
			if size >= 1<<20 {
				break
			}
		}
	}
	return out, j.wake, j.ended, nil
}
func (j *journal) finish(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.ended = true
	if err != nil {
		j.exitError = err.Error()
	}
	j.notify()
}

// waitEnded says whether the child's output ended (finish) within d.
func (j *journal) waitEnded(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		j.mu.Lock()
		ended, wake := j.ended, j.wake
		j.mu.Unlock()
		if ended {
			return true
		}
		select {
		case <-wake:
		case <-timer.C:
			return false
		}
	}
}

// status returns whether the child's output ended and the channel closed on the next change.
func (j *journal) status() (bool, <-chan struct{}) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.ended, j.wake
}

// last is the sequence of the last output appended.
func (j *journal) last() uint64 { j.mu.Lock(); defer j.mu.Unlock(); return j.seq }

func (j *journal) exitStatus() string { j.mu.Lock(); defer j.mu.Unlock(); return j.exitError }
