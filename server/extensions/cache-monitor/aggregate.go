package cachemonitor

import (
	"cmp"
	"math"
	"slices"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

type window struct {
	id   string
	size time.Duration
}

var windows = [...]window{{"1h", time.Hour}, {"24h", 24 * time.Hour}, {"7d", 7 * 24 * time.Hour}}

const coldInput = 50_000

type metrics struct {
	steps, input, write, read, cold, coldInput int64
}

func addCount(a, b int64) int64 {
	return a + min(b, math.MaxInt64-a)
}

func (m *metrics) add(entry wire.MachineUsageEntry, cold bool) {
	m.steps++
	m.input = addCount(m.input, entry.Input)
	m.write = addCount(m.write, entry.CacheWrite)
	m.read = addCount(m.read, entry.CacheRead)
	if cold {
		m.cold++
		m.coldInput = addCount(m.coldInput, entry.Input)
	}
}

func (m metrics) hit() (float64, bool) {
	total := float64(m.input) + float64(m.write) + float64(m.read)
	if total <= 0 {
		return 0, false
	}
	return float64(m.read) / total, true
}

type group struct{ engine, model string }

type sample struct {
	total   metrics
	groups  map[group]metrics
	gaps    [6]metrics
	engines map[string]*engineMetrics
}

type engineMetrics struct {
	total metrics
	gaps  [6]metrics
}

func gapBucket(gap time.Duration) int {
	for i, limit := range [...]time.Duration{time.Minute, 5 * time.Minute, 10 * time.Minute, time.Hour} {
		if gap <= limit {
			return i + 1
		}
	}
	return 5
}

func aggregate(entries []wire.MachineUsageEntry, window time.Duration) sample {
	result := sample{groups: make(map[group]metrics), engines: make(map[string]*engineMetrics)}
	for _, entry := range entries {
		if entry.AgeMs > window.Milliseconds() {
			continue
		}
		bucket := 0
		if entry.GapMs != nil {
			bucket = gapBucket(time.Duration(*entry.GapMs) * time.Millisecond)
		}
		cold := entry.GapMs != nil && entry.CacheRead == 0 && entry.Input >= coldInput
		result.total.add(entry, cold)
		result.gaps[bucket].add(entry, cold)
		engine := string(entry.Engine)
		if result.engines[engine] == nil {
			result.engines[engine] = &engineMetrics{}
		}
		result.engines[engine].total.add(entry, cold)
		result.engines[engine].gaps[bucket].add(entry, cold)
		key := group{engine, string(entry.Model)}
		values := result.groups[key]
		values.add(entry, cold)
		result.groups[key] = values
	}
	return result
}

func sortedGroups(s sample) []group {
	groups := make([]group, 0, len(s.groups))
	for g := range s.groups {
		groups = append(groups, g)
	}
	slices.SortFunc(groups, func(a, b group) int {
		if byEngine := cmp.Compare(a.engine, b.engine); byEngine != 0 {
			return byEngine
		}
		if bySteps := cmp.Compare(s.groups[b].steps, s.groups[a].steps); bySteps != 0 {
			return bySteps
		}
		return cmp.Compare(a.model, b.model)
	})
	return groups
}
