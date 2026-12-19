package node

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// refreshCodexAppHistoryCtx is refreshCodexAppHistory (codex_apphistory.go) with the history database read
// (writeCodexAppHistory) bounded by ctx as well as codexAppHistoryWait, so a budgeted caller (sessions.search's
// scan, sessions_search_scan.go) never waits past its own deadline for one chat's database read. The lock wait
// before it (codexAppHistoryLockWait) is unchanged: a caller that must not block at all should check ctx itself
// first. Every caller before sessions.search keeps calling refreshCodexAppHistory, which passes
// context.Background() here and so waits exactly as it always has.
func (n *Node) refreshCodexAppHistoryCtx(ctx context.Context, id string) error {
	src, t, ok := n.codexAppHistoryChat(id)
	if !ok {
		return nil
	}
	p := n.codexAppHistoryFile(src)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	release, err := lockCodexAppHistory(p + ".lock")
	if err != nil {
		n.logf("codex app history %s: %v", src.thread, err)
		return err
	}
	defer release()
	mark, size := readCodexHistoryMark(p)
	db := codexHistoryDBPath(src.home)
	history := ""
	if db != "" {
		history = fileStamp(db) + fileStamp(db+"-wal")
		if t.includeRunning {
			history = traexHistoryStamp(db, t.ID, history)
		}
	}
	if mark.Version == codexAppHistoryVersion && mark.Updated == t.UpdatedAtMs && mark.History == history && mark.Size == size && (!t.Paginated || mark.Lineage == t.RolloutPath) {
		return nil // up to date
	}
	if db == "" {
		return nil
	}
	codexAppHistoryFailed.Lock()
	f, failed := codexAppHistoryFailed.byPath[p]
	codexAppHistoryFailed.Unlock()
	if failed && f.updated == t.UpdatedAtMs && (time.Since(f.at) < codexAppHistoryRetrySoon || f.history == history && time.Since(f.at) < codexAppHistoryRetry) {
		return errors.New("Codex history is waiting to retry a failed read")
	}
	ctx, cancel := context.WithTimeout(ctx, codexAppHistoryWait)
	defer cancel()
	lineage := ""
	if t.Paginated {
		lineage = t.RolloutPath
	}
	grow := !t.includeRunning && mark.Version == codexAppHistoryVersion && mark.Size >= 0 && mark.Size == size && mark.TurnID != "" && mark.Lineage == lineage
	res, err := writeCodexAppHistory(ctx, db, t, p, mark, grow)
	if errors.Is(err, errCodexHistoryChanged) { // a written turn is not what it was (the App rolled back): anew
		res, err = writeCodexAppHistory(ctx, db, t, p, codexHistoryMark{Turn: -1}, false)
	}
	if err == nil {
		_, size = readCodexHistoryMark(p)
		err = writeCodexHistoryMark(p, codexHistoryMark{Version: codexAppHistoryVersion, Turn: res.turn, TurnID: res.turnID, Status: res.status,
			Updated: t.UpdatedAtMs, History: history, Size: size, Lineage: lineage})
	}
	codexAppHistoryFailed.Lock()
	if err != nil {
		codexAppHistoryFailed.byPath[p] = codexHistoryFailure{t.UpdatedAtMs, history, time.Now()}
	} else {
		delete(codexAppHistoryFailed.byPath, p)
	}
	codexAppHistoryFailed.Unlock()
	if err != nil {
		n.logf("codex app history %s: %v", src.thread, err)
		return err
	}
	n.mu.Lock()
	delete(n.metas, p)
	n.mu.Unlock()
	live := map[string]codexAppThread{}
	for id, row := range codexAppThreads(src.home) {
		live[id] = row
	}
	for id, row := range codexPaginatedThreads(src.home) {
		live[id] = row
	}
	pruneCodexAppHistory(filepath.Dir(p), codexHomeTag(src.home), live)
	return nil
}

// codexAppSearchCandidate is one Codex App chat, as sessions_search_scan.go's codex app pass sees it before its
// history file is necessarily up to date: id is the chat's session id as the node lists it (codexSourceID: the raw
// thread id in the legacy home, an opaque key in any other; what the registry, refreshCodexAppHistoryCtx and
// session.items key on), cwd and title are the App database's own (never stale: read fresh from it, not from a
// transcript that may not exist yet), and updated is the App's updated_at_ms, newest first.
type codexAppSearchCandidate struct {
	id         string
	cwd, title string
	updated    time.Time
	path       string // the App's own projected JSONL (codexAppHistoryFile): empty until refreshCodexAppHistoryCtx writes it
}

// codexSearchHome is a Codex home as the registry names its threads: canonical is the home codexSourceID keys on
// ("" when it cannot be named), legacy the home whose threads keep their raw ids.
func (n *Node) codexSearchHome(home string) (canonical, legacy string) {
	canonical = canonicalCodexHome(home, n.home)
	if r := n.codices; r != nil {
		r.mu.Lock()
		legacy = r.config.LegacyHome
		r.mu.Unlock()
	}
	return canonical, legacy
}

// codexAppSearchFile brings the transcript of the codex_app candidate id up to date and says where it is. skip: the
// chat is known here but has no App history to search (its rollout is its transcript, which the codex pass reads; or
// it is blocked or the assistant's own, which no read of the node shows). ok false otherwise when it could not be
// searched now (not registered yet, its history not readable or not written), which the scan reports as uncovered
// rather than as a chat with no hits.
func (n *Node) codexAppSearchFile(ctx context.Context, id string) (path string, skip, ok bool) {
	src, _, found := n.codexAppHistoryChat(id)
	if !found {
		_, known := n.codexSource(id)
		return "", known, false
	}
	if err := n.refreshCodexAppHistoryCtx(ctx, id); err != nil {
		return "", false, false
	}
	path = n.codexAppHistoryFile(src)
	if path == "" {
		return "", false, false
	}
	if _, err := os.Stat(path); err != nil {
		return "", false, false
	}
	return path, false, true
}

// codexAppSearchCandidates lists every Codex App chat in home, eligible by codexAgentEligible, newest first by the
// App's own updated_at_ms (never a file's mtime: the history file may not exist yet); one whose rollout is its
// transcript is left to the codex pass by the scan (codexAppSearchFile). keep spares the sessions the hub keeps
// from the Agent filter, as every other list and scan does.
func (n *Node) codexAppSearchCandidates(home string, keep map[string]bool) []codexAppSearchCandidate {
	canonical, legacy := n.codexSearchHome(home)
	if canonical == "" {
		return nil
	}
	var out []codexAppSearchCandidate
	seen := map[string]bool{}
	add := func(thread string, t codexAppThread) {
		if seen[thread] || !validID(thread) {
			return
		}
		seen[thread] = true
		id := codexSourceID(canonical, thread, legacy)
		path := n.codexAppHistoryFile(codexSource{home: canonical, thread: thread})
		if !n.codexAgentEligible(id, path, t.Cwd, keep) {
			return
		}
		out = append(out, codexAppSearchCandidate{id: id, cwd: t.Cwd, title: t.Title, updated: t.updated(), path: path})
	}
	for id, t := range codexAppThreads(home) {
		add(id, t)
	}
	for id, t := range codexPaginatedThreads(home) {
		add(id, t)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].updated.After(out[j].updated) })
	return out
}
