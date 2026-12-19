package node

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The session list is rebuilt every second (pollAgents) and reads every running claude's sessions/<pid>.json each
// time (liveClaudes): on a machine with 67 claudes that was 67 file reads and JSON decodes a second for files that
// change only when a claude writes its status. claudeFiles keeps each file as last parsed until its identity,
// size, or modification time changes. The pid check (sameProcess) still runs on every pass.
//
// A file whose modification time was within claudeFileRacy of when it was read is not kept: a claude rewrites its
// file in place (status busy → idle, the same size), and two writes inside one tick of the file system's clock
// would otherwise leave the first one cached (git's "racily clean" rule).
const (
	claudeFileRacy     = 2 * time.Second
	claudeFileMaxBytes = 64 << 10
)

// claudeFiles is the parsed sessions/<pid>.json by path, and each sessions directory's *.json names. The zero value is
// ready to use.
//
// A sessions directory keeps the file of every claude that did not exit cleanly (a crash, a kill): thousands on a
// machine running Agents for months, and the node's own usage probe left one every five minutes in each config
// directory before it let its claude exit (usagewindows_claude.go). Listing, stat-ing and checking the process of each
// on every pass cost 45 ms a pass at 5,400 such files (#19447). So the names are listed again only when the directory
// changed, and on Linux a file whose pid no process has is skipped before it is stat-ed (liveClaudes).
type claudeFiles struct {
	mu    sync.Mutex
	files map[string]claudeFile
	lists map[string]claudeList
}

// claudeList is one sessions directory's *.json names, sorted, as listed when the directory had modification time mod.
type claudeList struct {
	mod   time.Time
	names []string
}

type claudeFile struct {
	info os.FileInfo
	proc claudeProc
	ok   bool // the file decoded
}

// parse is path's claudeProc (without pid and dir), read again only when st says the file changed since it was kept;
// ok is false when the file did not read or decode.
func (c *claudeFiles) parse(path string, st os.FileInfo) (claudeProc, bool) {
	c.mu.Lock()
	e, hit := c.files[path]
	c.mu.Unlock()
	if hit && sameFileRead(e.info, st) {
		return e.proc, e.ok
	}
	f, err := os.Open(path)
	if err != nil {
		return claudeProc{}, false // gone meanwhile: nothing to keep
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, claudeFileMaxBytes+1))
	if err != nil || len(b) > claudeFileMaxBytes {
		return claudeProc{}, false
	}
	var p claudeProc
	ok := json.Unmarshal(b, &p) == nil
	// Keep the identity of the handle whose bytes were decoded. On Windows a path stat may look up its file ID
	// lazily, after another file has been renamed onto that path.
	var info os.FileInfo
	if time.Since(st.ModTime()) > claudeFileRacy {
		info, _ = f.Stat()
	}
	cacheable := info != nil && sameFileRead(info, st)
	c.mu.Lock()
	if cacheable {
		if c.files == nil {
			c.files = map[string]claudeFile{}
		}
		c.files[path] = claudeFile{info: info, proc: p, ok: ok}
	} else {
		delete(c.files, path)
	}
	c.mu.Unlock()
	return p, ok
}

// jsonNames is the *.json names in dir, sorted (what filepath.Glob(dir/*.json) lists, as names). They are read again
// only when the directory's modification time changed since they were listed (a file created, removed or renamed
// there), or when it was within claudeFileRacy of the listing: a file added in the same tick of the file system's clock
// would leave the time as it was. nil when dir cannot be read.
func (c *claudeFiles) jsonNames(dir string) []string {
	names, _ := c.jsonNamesSettled(dir)
	return names
}

// jsonNamesSettled is jsonNames together with whether dir's listing is settled past claudeFileRacy.
func (c *claudeFiles) jsonNamesSettled(dir string) ([]string, bool) {
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		c.mu.Lock()
		delete(c.lists, dir)
		c.mu.Unlock()
		parent, perr := os.Stat(filepath.Dir(dir))
		return nil, perr == nil && parent.IsDir() && time.Since(parent.ModTime()) > claudeFileRacy
	}
	c.mu.Lock()
	l, hit := c.lists[dir]
	c.mu.Unlock()
	if hit && l.mod.Equal(st.ModTime()) {
		return l.names, true
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, false
	}
	all, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		return nil, false
	}
	names := make([]string, 0, len(all))
	for _, name := range all {
		if strings.HasSuffix(name, ".json") {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	settled := time.Since(st.ModTime()) > claudeFileRacy
	c.mu.Lock()
	if c.lists == nil {
		c.lists = map[string]claudeList{}
	}
	if settled {
		c.lists[dir] = claudeList{mod: st.ModTime(), names: names}
	} else {
		delete(c.lists, dir)
	}
	c.mu.Unlock()
	return names, settled
}

// keep drops the kept files in dirs that were not listed this pass (their claude removed them on exit, or no process
// has their pid), so the map holds only files that exist and may be live. Files in other directories (another
// caller's scope) are left alone.
func (c *claudeFiles) keep(dirs []string, listed map[string]bool) {
	clean := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		clean[filepath.Clean(d)] = true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for path := range c.files {
		if !listed[path] && clean[filepath.Dir(path)] {
			delete(c.files, path)
		}
	}
}
