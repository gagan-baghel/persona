package models

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistant/launcherlist"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type taskViewMemoKey struct{}

// A task view shares discovery across rows. Its first failed read leaves that data unknown until the next view (#22219).
type taskViewMemo struct {
	catalogs   taskViewReads[launcherlist.Key, *MachineLauncherListing]
	here       taskViewReads[taskViewCatalogKey, []proto.Launcher]
	pickers    taskViewReads[taskViewCatalogKey, *taskViewPicker]
	agents     taskViewReads[taskViewLauncherKey, string]
	identities taskViewReads[taskViewLauncherKey, *TaskLauncherIdentity]
}

// WithLauncherViewMemo is ctx with a task view's memo of the launchers' reads (withTaskViewMemo).
func WithLauncherViewMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, taskViewMemoKey{}, &taskViewMemo{})
}

func TaskViewMemoFrom(ctx context.Context) *taskViewMemo {
	memo, _ := ctx.Value(taskViewMemoKey{}).(*taskViewMemo)
	return memo
}

// Keep the lock off the discovery path so unrelated keys can be read independently.
type taskViewReads[K comparable, V any] struct {
	mu    sync.Mutex
	reads map[K]func() V
}

func (m *taskViewReads[K, V]) read(key K, load func() V) V {
	m.mu.Lock()
	if m.reads == nil {
		m.reads = make(map[K]func() V)
	}
	get := m.reads[key]
	if get == nil {
		get = sync.OnceValue(load)
		m.reads[key] = get
	}
	m.mu.Unlock()
	return get()
}

type taskViewLauncherKey struct{ machine, name string }

// TaskLauncherIdentity is what a computer's launcher list says a task's launcher is (taskExecutionFingerprints).
type TaskLauncherIdentity struct{ Agent, Source, BaseURL, Model string }

// Identity is launcher name's identity on machine, read once per view with load.
func (m *taskViewMemo) Identity(machine, name string, load func() *TaskLauncherIdentity) *TaskLauncherIdentity {
	return m.identities.read(taskViewLauncherKey{machine, name}, load)
}

type taskViewCatalogKey struct {
	machine, host, unhidden string
	managedSnapshot         bool
}

func taskViewCatalogKeyFor(ctx context.Context, machine, host string) taskViewCatalogKey {
	names, _ := ctx.Value(unhiddenKey{}).([]string)
	if len(names) > 1 {
		names = slices.Clone(names)
		slices.Sort(names)
		names = slices.Compact(names)
	}
	_, snapshot := ctx.Value(ManagedSnapshotKey{}).([]StoredLauncher)
	return taskViewCatalogKey{machine: machine, host: host, unhidden: strings.Join(names, "\x00"), managedSnapshot: snapshot}
}

type taskViewPicker struct {
	list  []assistantwire.ConfiguredLauncher
	known bool
}

var errTaskViewCatalogUnavailable = errors.New("task view launcher catalog unavailable")

// Share the node's answer even when different saved launcher names must be unhidden for each row.
func (c *Component) readMachineLauncherListing(ctx context.Context, machine string, opts launcherlist.ReadOpts, out *MachineLauncherListing) error {
	memo := TaskViewMemoFrom(ctx)
	if memo == nil || opts.Refresh() || opts.BypassRead() {
		return c.CachedLauncherList(ctx, machine, opts, out)
	}
	key := launcherlist.KeyOf(cmp.Or(c.host.Canonical(machine), machine), opts.Host())
	listing := memo.catalogs.read(key, func() *MachineLauncherListing {
		var res MachineLauncherListing
		if err := c.CachedLauncherList(ctx, machine, opts, &res); err != nil {
			return nil
		}
		return &res
	})
	if listing == nil {
		return errTaskViewCatalogUnavailable
	}
	*out = *listing
	return nil
}
