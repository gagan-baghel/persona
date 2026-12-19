package memguard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime/metrics"
	"runtime/pprof"
	"slices"
	"strings"
	"time"
)

const (
	checkEvery = time.Minute
	// cooldown keeps a process that stays above its threshold from writing a snapshot every minute: the first one
	// shows where the memory went, and later ones only after it had time to change.
	cooldown = 10 * time.Minute
	// keep is how many snapshots the directory holds; the oldest go when a new one is written.
	keep         = 5
	heapSuffix   = ".heap.pprof"
	stacksSuffix = ".goroutines.txt"
	stampLayout  = "20060102T150405Z"
)

// snapshotStem is the name of a snapshot's file without its suffix, when name is one a watcher writes:
// <UTC time>-<role>-<pid><suffix>. The names sort by time across processes, and pruning never touches another file in
// the directory.
func snapshotStem(name string) (string, bool) {
	stem, ok := strings.CutSuffix(name, heapSuffix)
	if !ok {
		stem, ok = strings.CutSuffix(name, stacksSuffix)
	}
	stamp, rest, _ := strings.Cut(stem, "-")
	_, err := time.Parse(stampLayout, stamp)
	cut := strings.LastIndexByte(rest, '-')
	return stem, ok && err == nil && len(stamp) == len(stampLayout) && cut > 0 && isDigits(rest[cut+1:])
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// usage is one reading of the process's memory: inUse is what the soft limit counts (every mapped byte the runtime has
// not given back), live the heap that survived the last collection.
type usage struct {
	inUse, live, goroutines uint64
}

// watcher is one process's guard: the threshold it measures against and when it last wrote a snapshot.
type watcher struct {
	dir, role string
	pid       int
	threshold uint64
	now       func() time.Time
	read      func() usage
	write     func(base string) error
	logf      func(string, ...any)
	last      time.Time // zero: none yet
}

func newWatcher(role, dir string, threshold int64, logf func(string, ...any)) *watcher {
	return &watcher{dir: dir, role: role, pid: os.Getpid(), threshold: uint64(threshold), now: time.Now, read: readUsage,
		write: writeSnapshot, logf: logf}
}

func (w *watcher) run(ctx context.Context) {
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			w.step()
		}
	}
}

// step reads the memory once and writes a snapshot when it is past the threshold and the cooldown has passed.
func (w *watcher) step() {
	u := w.read()
	now := w.now()
	if u.inUse < w.threshold || !w.last.IsZero() && now.Sub(w.last) < cooldown {
		return
	}
	w.last = now
	name := fmt.Sprintf("%s-%s-%d", now.UTC().Format(stampLayout), w.role, w.pid)
	err := os.MkdirAll(w.dir, 0o700)
	if err == nil {
		err = w.write(filepath.Join(w.dir, name))
	}
	if err != nil {
		w.logf("memguard: %d MiB in use (live heap %d MiB, %d goroutines) is past %d MiB; the snapshot failed: %v",
			u.inUse/mib, u.live/mib, u.goroutines, w.threshold/mib, err)
		return
	}
	removed := prune(w.dir, keep)
	w.logf("memguard: %d MiB in use (live heap %d MiB, %d goroutines) is past %d MiB; wrote snapshot %s (heap and goroutines), removed %d older",
		u.inUse/mib, u.live/mib, u.goroutines, w.threshold/mib, name, removed)
}

// readUsage reads the runtime's own metrics: no stop-the-world, unlike runtime.ReadMemStats.
func readUsage() usage {
	samples := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
		{Name: "/gc/heap/live:bytes"},
		{Name: "/sched/goroutines:goroutines"},
	}
	metrics.Read(samples)
	value := func(i int) uint64 {
		if samples[i].Value.Kind() != metrics.KindUint64 {
			return 0
		}
		return samples[i].Value.Uint64()
	}
	total, released := value(0), value(1)
	return usage{inUse: total - min(released, total), live: value(2), goroutines: value(3)}
}

// writeSnapshot writes base's heap profile and its goroutines' stacks, grouped with their counts (debug 1: function
// names and source lines, never argument values), each file readable by the user alone.
func writeSnapshot(base string) error {
	heap := func(f *os.File) error { return pprof.WriteHeapProfile(f) }
	stacks := func(f *os.File) error { return pprof.Lookup("goroutine").WriteTo(f, 1) }
	return errors.Join(writeFile(base+heapSuffix, heap), writeFile(base+stacksSuffix, stacks))
}

func writeFile(name string, fill func(*os.File) error) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(fill(f), f.Close())
}

// prune removes all but the newest n snapshots in dir (both files of each) and says how many snapshots it removed.
func prune(dir string, n int) int {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	files := map[string][]string{} // by snapshot: its files
	for _, e := range entries {
		if stem, ok := snapshotStem(e.Name()); ok && e.Type().IsRegular() {
			files[stem] = append(files[stem], e.Name())
		}
	}
	stems := make([]string, 0, len(files))
	for stem := range files {
		stems = append(stems, stem)
	}
	slices.Sort(stems)
	removed := 0
	for _, stem := range stems[:max(0, len(stems)-n)] {
		for _, name := range files[stem] {
			_ = os.Remove(filepath.Join(dir, name))
		}
		removed++
	}
	return removed
}
