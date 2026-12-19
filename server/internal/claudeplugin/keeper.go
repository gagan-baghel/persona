package claudeplugin

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/fslock"
	"github.com/nwverse/persona/server/internal/proto"
)

// Keeper is the resident node's side: a check soon after it starts, then every Every, sooner after a failure
// (Backoff), and the latest status for node.info and the hub. A status a `claude-plugin` command wrote meanwhile (the
// status file changed) is taken and passed on too.
type Keeper struct {
	m *Manager
	// First, Every, Backoff and Poll are the timings (defaults below; tests shorten them).
	First   time.Duration
	Every   time.Duration
	Backoff []time.Duration
	Poll    time.Duration

	mu      sync.Mutex
	status  *proto.ClaudePlugin
	written time.Time // the status file's time when this keeper last wrote or read it
	subs    map[int]func(proto.ClaudePlugin)
	nextSub int
	wake    chan struct{}
}

// Default timings: the first check a little after the node starts (it has connections to take first), then hourly;
// a failed one again after 1, 5 and 15 minutes, then hourly. The status file is looked at every 30 s.
var (
	DefaultFirst   = 20 * time.Second
	DefaultEvery   = time.Hour
	DefaultBackoff = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute}
	DefaultPoll    = 30 * time.Second
)

// NewKeeper keeps the plugin with m. The last status a check left is the status until this keeper's first check.
func NewKeeper(m *Manager) *Keeper {
	k := &Keeper{m: m, First: DefaultFirst, Every: DefaultEvery, Backoff: DefaultBackoff, Poll: DefaultPoll,
		subs: map[int]func(proto.ClaudePlugin){}, wake: make(chan struct{}, 1)}
	if st, err := ReadStatus(m.DataDir); err == nil {
		copied := cloneStatus(*st)
		k.status = &copied
		k.written = k.statusTime()
	}
	return k
}

// Status is the latest status (nil before any check here or before).
func (k *Keeper) Status() *proto.ClaudePlugin {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.status == nil {
		return nil
	}
	st := cloneStatus(*k.status)
	return &st
}

func cloneStatus(st proto.ClaudePlugin) proto.ClaudePlugin {
	st.ConfigDirs = slices.Clone(st.ConfigDirs)
	return st
}

func (k *Keeper) pollInterval() time.Duration {
	if k.Poll > 0 {
		return k.Poll
	}
	return DefaultPoll
}

func (k *Keeper) everyInterval() time.Duration {
	if k.Every > 0 {
		return k.Every
	}
	return DefaultEvery
}

// Subscribe calls f with every new status until the returned function is called.
func (k *Keeper) Subscribe(f func(proto.ClaudePlugin)) func() {
	k.mu.Lock()
	defer k.mu.Unlock()
	id := k.nextSub
	k.nextSub++
	k.subs[id] = f
	return func() {
		k.mu.Lock()
		delete(k.subs, id)
		k.mu.Unlock()
	}
}

// PluginID is the id of the plugin this build carries ("" when it carries none).
func (k *Keeper) PluginID() string {
	if k.m.Bundle == nil {
		return ""
	}
	return k.m.Bundle.ID()
}

// Owns is the manager's Owns: whether the plugin id that a session of config directory dir is asked to turn on is
// this build's own, installed from the node's own folder.
func (k *Keeper) Owns(ctx context.Context, id, dir string) (bool, string) {
	return k.m.Owns(ctx, id, dir)
}

// Wake asks for a check now.
func (k *Keeper) Wake() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// Run checks until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	failures := 0
	next := max(k.First, 0)
	for {
		timer := time.NewTimer(next)
		poll := time.NewTicker(k.pollInterval())
	wait:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				poll.Stop()
				return
			case <-timer.C:
				break wait
			case <-k.wake:
				timer.Stop()
				break wait
			case <-poll.C:
				k.takeWritten()
			}
		}
		poll.Stop()
		st, err := k.m.Do(ctx, OpCheck)
		if ctx.Err() != nil {
			return
		}
		every := k.everyInterval()
		if err != nil || st.State == proto.ClaudePluginError {
			if failures < len(k.Backoff) && k.Backoff[failures] > 0 {
				next = k.Backoff[failures]
			} else {
				next = every
			}
			failures++
		} else {
			failures, next = 0, every
		}
		st.NextCheck = time.Now().Add(next).UTC()
		k.publish(st, true)
	}
}

// takeWritten passes on a status a command wrote since this keeper last looked.
func (k *Keeper) takeWritten() {
	t := k.statusTime()
	k.mu.Lock()
	same := t.IsZero() || t.Equal(k.written)
	k.mu.Unlock()
	if same {
		return
	}
	st, err := ReadStatus(k.m.DataDir)
	if err != nil {
		return
	}
	k.publish(*st, false)
}

func (k *Keeper) statusTime() time.Time {
	fi, err := os.Stat(filepath.Join(k.m.DataDir, StatusFile))
	if err != nil {
		return time.Time{}
	}
	return fi.ModTime()
}

// publish makes st the status and tells the subscribers when it says something new. save writes it to the status
// file first (the check wrote it without NextCheck), unless another command updated the status file meanwhile.
func (k *Keeper) publish(st proto.ClaudePlugin, save bool) {
	var t time.Time
	if save {
		if unlock, err := fslock.LockFile(filepath.Join(k.m.DataDir, lockName)); err == nil {
			if !st.CheckedAt.IsZero() {
				if cur, err := ReadStatus(k.m.DataDir); err == nil && (!cur.CheckedAt.Equal(st.CheckedAt) || !sameStatus(*cur, st)) {
					st = *cur
				} else {
					_ = writeStatus(k.m.DataDir, st)
				}
			} else {
				_ = writeStatus(k.m.DataDir, st)
			}
			t = k.statusTime()
			unlock()
		} else {
			_ = writeStatus(k.m.DataDir, st)
			t = k.statusTime()
		}
	} else {
		t = k.statusTime()
	}
	stored := cloneStatus(st)
	k.mu.Lock()
	k.written = t
	news := k.status == nil || !sameStatus(*k.status, stored)
	k.status = &stored
	subs := make([]func(proto.ClaudePlugin), 0, len(k.subs))
	for _, f := range k.subs {
		subs = append(subs, f)
	}
	k.mu.Unlock()
	if !news {
		return
	}
	for _, f := range subs {
		f(cloneStatus(stored))
	}
}

// sameStatus: a and b say the same but for when they were checked.
func sameStatus(a, b proto.ClaudePlugin) bool {
	a.CheckedAt, a.NextCheck, b.CheckedAt, b.NextCheck = time.Time{}, time.Time{}, time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}
