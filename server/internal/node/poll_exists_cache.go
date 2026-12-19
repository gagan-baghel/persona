package node

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/node/nodekit"
)

const (
	pollExistsMax    = nodekit.PollExistsMax
	pollDirNamesMax  = nodekit.PollDirNamesMax
	pollExistsMaxAge = nodekit.PollExistsMaxAge
	pollExistsSettle = nodekit.PollExistsSettle
	pollExistsOn     = nodekit.PollExistsOn
)

type pollExistsCache = nodekit.PollExistsCache
type pollDirNamesCache = nodekit.PollDirNamesCache

var readDirNames = nodekit.ReadDirNames

func (n *Node) newPollListPass() *codexListPass {
	p := newCodexListPass()
	if pollExistsOn {
		p.pollExists = &n.pollExists
		p.pollExistsAt = time.Now()
		p.lstatPath = os.Lstat
		p.pollDirNames = &n.pollDirNames
		p.readDirNames = nodekit.ReadDirNames
	}
	return p
}

// pathPresence reports the directory bit and any lookup error. The rollout and App history lookups accept any
// successful stat, while a known transcript path must be a non-directory.
func (p *codexListPass) pathPresence(path string) (isDir bool, err error) {
	if p != nil && p.pollExists != nil {
		if _, seen := p.stats[path]; !seen {
			dir, missing := p.settledPollParent(path)
			if missing {
				return false, os.ErrNotExist
			}
			if dir != nil {
				return p.pollExists.PathPresence(path, dir, p.pollExistsAt, p.lstatPath, p.stat, func(info os.FileInfo) {
					p.stats[path] = codexStat{info: info}
				})
			}
		}
	}
	info, err := p.stat(path)
	return err == nil && info.IsDir(), err
}

// settledPollParent returns a directory eligible for caching, or reports a missing parent for this pass alone.
func (p *codexListPass) settledPollParent(path string) (os.FileInfo, bool) {
	// Splitting a relative or unclean path could check a different directory than the kernel would traverse.
	if !nodekit.CleanAbsolutePollPath(path) {
		return nil, false
	}
	dir, err := p.stat(nodekit.PollParentDir(path))
	if err != nil || !dir.IsDir() {
		return nil, errors.Is(err, os.ErrNotExist)
	}
	if !nodekit.SettledFileInfo(dir, p.pollExistsAt) {
		return nil, false
	}
	return dir, false
}

// archiveStat returns FileInfo for a compressed Codex rollout archive (.jsonl.zst), reusing settled regular-file
// metadata from pollExists across polling passes while falling back to pass.stat for plain .jsonl and unsettled paths.
func (p *codexListPass) archiveStat(path string) (os.FileInfo, error) {
	if p == nil || p.pollExists == nil || !strings.HasSuffix(path, ".jsonl.zst") {
		return p.stat(path)
	}
	if st, seen := p.stats[path]; seen {
		return st.info, st.err
	}
	dir, missing := p.settledPollParent(path)
	if missing {
		p.stats[path] = codexStat{err: os.ErrNotExist}
		return nil, os.ErrNotExist
	}
	if dir != nil {
		info, err := p.pollExists.ArchiveStat(path, dir, p.pollExistsAt, p.lstatPath, p.stat)
		if info != nil || errors.Is(err, os.ErrNotExist) {
			p.stats[path] = codexStat{info: info, err: err}
		}
		return info, err
	}
	return p.stat(path)
}

// dirNames lists sorted entry names, including any read before an error. Treat the returned slice as read-only.
// Directory stamps can validate the list of names only. File metadata and contents need their own lookups.
func (p *codexListPass) dirNames(dir string) ([]string, error) {
	stat, read := os.Stat, nodekit.ReadDirNames
	var cache *pollDirNamesCache
	var at time.Time
	if p != nil && p.pollExists != nil {
		stat, read, cache, at = p.stat, p.readDirNames, p.pollDirNames, p.pollExistsAt
	}
	return cache.DirNames(dir, at, stat, read)
}
