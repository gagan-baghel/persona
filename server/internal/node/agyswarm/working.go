package agyswarm

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/node/agysubagent"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	// workingRostersMax bounds the rosters kept, far above the Swarms one computer lists.
	workingRostersMax = 512
	// rosterSettled: a roster written less than this ago may be written again within the same file time.
	rosterSettled    = time.Second
	workerNameMaxLen = 200
	// workerQuiet is how long a worker counts without a sign of life: as long as a native subagent.
	workerQuiet = agysubagent.StaleRunningAfter
)

// Working is the Swarm workers in a turn, as background work of their coordinator (#34430). The coordinator ends its
// own turn while they work and is woken when one posts to it. The zero value is ready to use.
type Working struct {
	mu      sync.Mutex
	rosters map[string]workingRoster // by the path of members.json
	// homes is the data directory a worker's conversation database was found in, by its conversation, when that is
	// not its coordinator's: a managed profile keeps its conversations to itself beside the shared brain.
	homes map[string]string
}

// workingRoster is what one read of members.json said.
type workingRoster struct {
	file    os.FileInfo
	workers []workingWorker
}

// workingWorker is a worker in a turn. since is when the roster that first said so was written.
type workingWorker struct {
	name, conversation string
	since              time.Time
}

// AddWorking adds the working workers of each row's Swarm to the row as background work, up to most tasks a row. tasks
// are a row's workers. The tasks go into a new slice: a runtime's row shares its own.
func AddWorking(list []proto.Session, most int, tasks func(proto.Session) []proto.BackgroundTask) {
	for i := range list {
		s := &list[i]
		add := tasks(*s)
		add = add[:min(len(add), max(most-len(s.Background), 0))]
		if len(add) > 0 {
			s.Background = slices.Concat(s.Background, add)
			s.BackgroundWaiting, s.BackgroundStalledSince = false, 0 // judged on its commands alone
		}
	}
}

// Tasks are the workers of conversation's Swarm that work at now, as tasks in their names' order. agy writes
// members.json only when a member changes state, so a worker stays listed as working there when its agy was killed or
// its turn failed. Such a worker counts until it showed no sign of life for workerQuiet: neither the roster that put it
// to work nor a write to its own conversation. ended, when given, says the workers' agy is gone; it is asked only when
// one counts. dataDirs, when given, are the other data directories a worker's database can be in (wroteSince). A
// conversation with no Swarm costs one lstat, an unchanged roster is not read again.
func (w *Working) Tasks(root, conversation string, now time.Time, ended func() bool, dataDirs func() []string) []proto.BackgroundTask {
	if root == "" || !ValidConversationID(conversation) {
		return nil
	}
	var tasks []proto.BackgroundTask
	for _, worker := range w.roster(root, conversation, now) {
		if alive := now.Add(-workerQuiet); worker.since.Before(alive) && !w.wroteSince(root, worker.conversation, alive, dataDirs) {
			continue
		}
		tasks = append(tasks, proto.BackgroundTask{
			ID:          proto.BackgroundTaskID(conversation + "/swarm/" + worker.name),
			Kind:        proto.BackgroundTaskKindAgent,
			Description: worker.name,
			StartedAt:   worker.since,
		})
	}
	if ended != nil && len(tasks) > 0 && ended() {
		return nil
	}
	return tasks
}

// roster is the working workers members.json lists, from the last read of it while the file is the same.
func (w *Working) roster(root, conversation string, now time.Time) []workingWorker {
	path := filepath.Join(root, "brain", conversation, filepath.FromSlash(swarmDirRel), swarmMembersFile)
	info, err := os.Lstat(path)
	w.mu.Lock()
	defer w.mu.Unlock()
	last, known := w.rosters[path]
	if err != nil {
		delete(w.rosters, path)
		return nil
	}
	if known && os.SameFile(info, last.file) && info.Size() == last.file.Size() &&
		info.ModTime().Equal(last.file.ModTime()) && now.Sub(info.ModTime()) > rosterSettled {
		return last.workers
	}
	raw, ok := readMembers(root, conversation)
	if !ok {
		delete(w.rosters, path)
		return nil
	}
	var roster rawSwarmRoster
	if json.Unmarshal(raw, &roster) != nil {
		return last.workers // agy is writing it: what it said before holds until it can be read
	}
	next := workingRoster{file: info}
	for _, name := range slices.Sorted(maps.Keys(roster.Members)) {
		member := roster.Members[name]
		if member.Role != "worker" || strings.TrimSpace(name) == "" ||
			MemberState(member.Phase, member.WakeMode, member.Killed) != proto.SwarmMemberStateWorking {
			continue
		}
		shown, _ := truncateUTF8(name, workerNameMaxLen)
		worker := workingWorker{name: shown, conversation: strings.TrimSpace(member.ConversationID), since: info.ModTime()}
		if i := slices.IndexFunc(last.workers, func(o workingWorker) bool {
			return o.name == worker.name && o.conversation == worker.conversation
		}); i >= 0 {
			worker.since = last.workers[i].since
		}
		next.workers = append(next.workers, worker)
	}
	if w.rosters == nil || !known && len(w.rosters) >= workingRostersMax {
		w.rosters, w.homes = make(map[string]workingRoster), nil
	}
	w.rosters[path] = next
	return next.workers
}

// readMembers reads members.json inside the conversation's verified brain directory.
func readMembers(root, conversation string) ([]byte, bool) {
	brain, err := OpenBrainDir(root, conversation)
	if err != nil {
		return nil, false
	}
	defer brain.Close()
	swarmRoot, err := openSwarmRoot(brain)
	if err != nil {
		return nil, false
	}
	defer swarmRoot.Close()
	raw, exists, oversized := readRegularCapped(swarmRoot, swarmMembersFile, swarmMembersMaxBytes)
	return raw, exists && !oversized
}

// wroteSince: a worker's conversation was written at or after since. These are the files the Antigravity companion
// takes for a worker's progress too (integrations/antigravity/src/work-progress.ts writtenAt). Its brain is shared,
// its database is in root, or in another data directory that dataDirs name: they are asked only when neither root
// nor the directory it was last found in keeps it.
func (w *Working) wroteSince(root, conversation string, since time.Time, dataDirs func() []string) bool {
	if !ValidConversationID(conversation) {
		return false
	}
	logs := filepath.Join(root, "brain", conversation, systemGeneratedDir, "logs")
	for _, path := range []string{filepath.Join(logs, "transcript.jsonl"), filepath.Join(logs, "transcript_full.jsonl")} {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && !info.ModTime().Before(since) {
			return true
		}
	}
	if kept, written := databaseWritten(root, conversation, since); kept {
		return written
	}
	w.mu.Lock()
	home := w.homes[conversation]
	w.mu.Unlock()
	if kept, written := databaseWritten(home, conversation, since); kept {
		return written
	}
	if dataDirs == nil {
		return false
	}
	for _, dir := range dataDirs() {
		if kept, written := databaseWritten(dir, conversation, since); kept && dir != root && dir != home {
			w.mu.Lock()
			if w.homes == nil || len(w.homes) >= workingRostersMax {
				w.homes = make(map[string]string)
			}
			w.homes[conversation] = dir
			w.mu.Unlock()
			return written
		}
	}
	return false
}

// databaseWritten says whether dir keeps conversation's database, and whether that was written at or after since.
func databaseWritten(dir, conversation string, since time.Time) (kept, written bool) {
	if dir == "" {
		return false, false
	}
	database := filepath.Join(dir, "conversations", conversation+".db")
	for _, path := range []string{database + "-wal", database} {
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			kept, written = true, written || !info.ModTime().Before(since)
		}
	}
	return kept, written
}
