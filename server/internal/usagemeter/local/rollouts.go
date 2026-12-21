package local

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/node/codexrewrite"
	"github.com/nwverse/persona/server/internal/node/usagezst"
)

const CodexHeaderLineMax = 8 << 20

const CodexWindow = 14 * 24 * time.Hour

// allRolloutPaths is every rollout file of a home on disk, whenever it was written, archived ones too: what a token
// usage backfill reaching further back than rollouts' two weeks reads.
func allRolloutPaths(home string) []string {
	paths, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*.jsonl*"))
	archived, _ := filepath.Glob(filepath.Join(home, "archived_sessions", "rollout-*.jsonl*"))
	return slices.DeleteFunc(append(paths, archived...), func(path string) bool { return codexrewrite.RolloutID(path) == "" })
}

// RecentRolloutDirs includes today and each calendar day in the scan window.
func RecentRolloutDirs(home string, now time.Time) []string {
	var dirs []string
	for d := 0; d <= int(CodexWindow/(24*time.Hour)); d++ {
		day := now.AddDate(0, 0, -d)
		dirs = append(dirs, filepath.Join(home, "sessions", day.Format("2006"), day.Format("01"), day.Format("02")))
	}
	return dirs
}

// RolloutBefore is the live index's order, including its tie-break for copied requests.
func RolloutBefore(a string, at time.Time, b string, bt time.Time) bool {
	if at.Equal(bt) {
		return a > b
	}
	return at.After(bt)
}

// The standalone reader has no live rollout index. As in that index, older directories
// and archives contribute only recently modified files. Keep every continuation.
func (g *localUsageGuard) recentRollouts(home string) []string {
	now := time.Now()
	recent := RecentRolloutDirs(home, now)
	paths := allRolloutPaths(home)
	modified := make(map[string]time.Time)
	paths = slices.DeleteFunc(paths, func(path string) bool {
		st, err := os.Stat(path)
		if err != nil || now.Sub(st.ModTime()) > CodexWindow && !slices.Contains(recent, filepath.Dir(path)) {
			return true
		}
		id := codexrewrite.RolloutID(path)
		if !strings.HasSuffix(strings.TrimSuffix(path, ".zst"), id+".jsonl") && !g.hasThreadHeader(path) {
			return true
		}
		modified[path] = st.ModTime()
		return false
	})
	sort.Slice(paths, func(i, j int) bool {
		a, b := paths[i], paths[j]
		return RolloutBefore(a, modified[a], b, modified[b])
	})
	return paths
}

// A filename ending in a continuation UUID is ambiguous until session_meta names the thread.
func (g *localUsageGuard) hasThreadHeader(path string) bool {
	f, ok := g.open(path)
	if !ok {
		return false
	}
	defer f.Close()
	r, closeReader, err := usagezst.OpenFile(f)
	if err != nil {
		return false
	}
	defer closeReader()
	line, _ := bufio.NewReader(io.LimitReader(r, CodexHeaderLineMax)).ReadBytes('\n')
	header, ok := ParseRolloutHeader(line)
	return ok && codexrewrite.IsUUID(header.ID)
}

type rolloutPayload struct {
	ID           string          `json:"id"`
	Cwd          string          `json:"cwd"`
	SessionID    string          `json:"session_id"`
	ParentThread string          `json:"parent_thread_id"`
	ForkedFrom   string          `json:"forked_from_id"`
	ThreadSource string          `json:"thread_source"`
	Source       json.RawMessage `json:"source"`
}

// ParseRolloutHeader validates the same session metadata for the live index and
// standalone scan. A malformed field also invalidates an otherwise valid thread ID.
func ParseRolloutHeader(line []byte) (rolloutPayload, bool) {
	var header struct {
		Type    string         `json:"type"`
		Payload rolloutPayload `json:"payload"`
	}
	if json.Unmarshal(line, &header) != nil || header.Type != "session_meta" {
		return rolloutPayload{}, false
	}
	return header.Payload, true
}
