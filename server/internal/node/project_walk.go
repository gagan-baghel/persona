package node

import (
	"os"
	"sync"
	"time"

	usagemeterlocal "github.com/nwverse/persona/server/internal/usagemeter/local"
)

const projectDirectoryCacheSize = 8192

// projectDirectoryCache keeps directory entries only. A transcript can grow
// without changing its parent directory, so callers still stat each file.
type projectDirectoryCache struct {
	mu   sync.Mutex
	dirs *lru[string, projectDirectory]
}

type projectDirectory struct {
	info    os.FileInfo
	entries []os.DirEntry
}

func (c *projectDirectoryCache) readDir(path string) []os.DirEntry {
	if c == nil {
		entries, _ := os.ReadDir(path)
		return entries
	}
	st, statErr := os.Stat(path)
	c.mu.Lock()
	if c.dirs == nil {
		c.dirs = newLRU[string, projectDirectory](projectDirectoryCacheSize)
	}
	if statErr != nil || !st.IsDir() {
		c.dirs.delete(path)
		c.mu.Unlock()
		return nil
	}
	if old, ok := c.dirs.get(path); ok && sameFileRead(old.info, st) {
		c.mu.Unlock()
		return old.entries
	}
	c.dirs.delete(path)
	c.mu.Unlock()

	entries, err := os.ReadDir(path)
	// Re-list a recently modified directory until its stamp is old enough to
	// distinguish two changes within one tick of the filesystem clock.
	if err == nil && time.Since(st.ModTime()) > claudeFileRacy {
		if after, err := os.Stat(path); err == nil && sameFileRead(st, after) {
			c.mu.Lock()
			c.dirs.put(path, projectDirectory{info: after, entries: entries})
			c.mu.Unlock()
		}
	}
	return entries
}

// projectTranscripts lists what globProjects("*", "*.jsonl"), globProjects("*", "*", "subagents", "*.jsonl") and
// globProjects("*", "*", "subagents", "workflows", "*", "agent-*.jsonl") list, in the same order: every projects
// directory's transcripts, then every one's subagent transcripts, then the transcripts of its workflow runs' agents
// (workflows.go; the usage meter missed them until #9255). The usage meter asks for them every 10 seconds; globs read each
// projects directory once per pattern, and stat every transcript to learn it is not a directory. One walk reads each
// directory once and takes that from the directory entry (walkProjects).
func (n *Node) projectTranscripts() []string {
	return usagemeterlocal.ProjectTranscripts(n.projectDirs(), func(root string) bool {
		return n.sessionScope == nil || sessionScopeWithin(n.sessionScope.claude, root)
	}, n.scopedTranscript, n.projectDirectories.readDir)
}

// walkProjects returns what filepath.Glob returns for root/*/*.jsonl (mains), root/*/*/subagents/*.jsonl (subs) and
// root/*/*/subagents/workflows/*/agent-*.jsonl (flows: a workflow run's agents), root holding no glob metacharacters:
// the same names in the same order (sorted per directory, as Glob reads them), any kind of file matching the last
// part. Glob stats each candidate directory; here a directory entry that is a regular file is passed over without one,
// a directory is read at once, and only anything else (a symlink, or a kind the system does not report) is stat'ed
// first, so a link reaches what Glob reaches through it.
func walkProjects(root string) (mains, subs, flows []string) {
	return (*projectDirectoryCache)(nil).walk(root, true)
}

func (c *projectDirectoryCache) walk(root string, nested bool) (mains, subs, flows []string) {
	if c == nil {
		return usagemeterlocal.WalkProjects(root, nested, nil)
	}
	return usagemeterlocal.WalkProjects(root, nested, c.readDir)
}

func hasGlobMeta(path string) bool { return usagemeterlocal.HasGlobMeta(path) }
