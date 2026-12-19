package node

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Managed views (assistant.view_materialize): the manager renders a managed rulebook and asks a node to write it into
// a Markdown file a person or a tool on that computer reads. The node writes only where its own configuration says:
// view-targets.json in its data folder maps a slug to the files, and the manager names nothing but the slug. Each
// file is reached through an os.Root on its folder, so a symbolic link out of the folder is refused, and a target file
// that is itself a link is refused too. A file someone edited by hand since the last write is kept as a backup before
// it is replaced; the history file's managed region is replaced and everything outside it is kept byte for byte.

func init() { nodeRPC(assistantwire.MethodViewMaterialize, (*Node).viewMaterialize) }

// viewTargetsFile is the name of the node's view target configuration in its data folder.
const viewTargetsFile = "view-targets.json"

// viewStateFile records, in a target's folder, the digest of each active file as the node last wrote it.
const viewStateFile = ".persona-view-state.json"

// viewBackupsKept is how many hand-edit backups of one active file are kept.
const viewBackupsKept = 3

// The managed history region's markers, and the marker above history that was in the file before it was managed.
const (
	viewHistoryStart  = "<!-- managed-history-start -->"
	viewHistoryEnd    = "<!-- managed-history-end -->"
	viewLegacyHistory = "<!-- legacy-history-archive -->"
)

// viewBackupStamp is the time in a backup's name: sortable, and unique enough that two backups never share one.
const viewBackupStamp = "20060102T150405.000000000Z"

// viewMaterializeMu serializes writes: two calls for targets in one folder share its state file.
var viewMaterializeMu sync.Mutex

// A viewTarget is where one slug's view is written on this computer.
type viewTarget struct {
	// ActivePath is the absolute path of the file that holds the current rendering.
	ActivePath string `json:"active_path"`
	// HistoryPath, optional, is the absolute path of the file whose managed region holds the history.
	HistoryPath string `json:"history_path,omitempty"`
	// GitCommit commits the files written, and only them, when their folder is in a git work tree.
	GitCommit bool `json:"git_commit,omitempty"`
}

// viewTargetsConfig is view-targets.json.
type viewTargetsConfig struct {
	ViewTargets map[string]viewTarget `json:"view_targets"`
}

// viewTargets reads this computer's view targets. A missing file is no targets: every slug is refused.
func (n *Node) viewTargets() (map[string]viewTarget, error) {
	data, err := os.ReadFile(filepath.Join(n.dir, viewTargetsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg viewTargetsConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", viewTargetsFile, err)
	}
	return cfg.ViewTargets, nil
}

func viewError(code, msg string) error { return &rpc.Error{Code: code, Message: msg} }

func (n *Node) viewMaterialize(ctx context.Context, req assistantwire.ViewMaterializeRequest) (assistantwire.ViewMaterializeResponse, error) {
	res := assistantwire.ViewMaterializeResponse{TargetSlug: req.TargetSlug, Rev: req.Rev}
	targets, err := n.viewTargets()
	if err != nil {
		return res, err
	}
	target, ok := targets[req.TargetSlug]
	if !ok || req.TargetSlug == "" {
		return res, viewError(assistantwire.CodeViewTargetNotAllowed, "view target not allowed on this computer")
	}
	if !filepath.IsAbs(target.ActivePath) || (target.HistoryPath != "" && !filepath.IsAbs(target.HistoryPath)) {
		return res, viewError(assistantwire.CodeViewUnsafePath, "view target paths must be absolute")
	}
	sum := sha256.Sum256([]byte(req.ActiveMarkdown))
	digest := hex.EncodeToString(sum[:])
	if !strings.EqualFold(req.ActiveSHA256, digest) {
		return res, viewError(assistantwire.CodeViewBadDigest, "active_sha256 does not match active_markdown")
	}

	viewMaterializeMu.Lock()
	defer viewMaterializeMu.Unlock()
	now := time.Now().UTC()
	var written []string
	if err := materializeActive(target.ActivePath, []byte(req.ActiveMarkdown), digest, req.Rev, now, &res); err != nil {
		return res, err
	}
	if res.ActiveWritten {
		written = append(written, target.ActivePath)
	}
	if target.HistoryPath != "" && req.HistoryMarkdown != "" {
		changed, err := materializeHistory(target.HistoryPath, req.HistoryMarkdown)
		if err != nil {
			return res, err
		}
		if res.HistoryWritten = changed; changed {
			written = append(written, target.HistoryPath)
		}
	}
	if target.GitCommit && len(written) > 0 {
		sha, failure, err := viewGitCommit(ctx, written, req.TargetSlug, req.Rev, req.Reason)
		res.GitCommitted, res.GitCommit = sha != "", sha
		if err != nil {
			res.GitError, res.GitErrorMessage = failure, err.Error()
		}
	}
	return res, nil
}

// viewRoot opens the folder of path as an os.Root and returns it with the file's name in it. The file must not be a
// symbolic link; the root refuses any link that leads out of the folder.
func viewRoot(path string) (*os.Root, string, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, "", viewError(assistantwire.CodeViewUnsafePath, "cannot open the view target's folder")
	}
	name := filepath.Base(path)
	if st, err := root.Lstat(name); err == nil && st.Mode()&fs.ModeSymlink != 0 {
		root.Close()
		return nil, "", viewError(assistantwire.CodeViewUnsafePath, "the view target is a symbolic link")
	} else if err == nil && !st.Mode().IsRegular() {
		root.Close()
		return nil, "", viewError(assistantwire.CodeViewUnsafePath, "the view target is not a regular file")
	}
	return root, name, nil
}

// readRootFile reads name in root; a missing file is nil content and exists false.
func readRootFile(root *os.Root, name string) (data []byte, exists bool, err error) {
	f, err := root.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err = io.ReadAll(f)
	return data, err == nil, err
}

// viewState is the state file: per active file name, the digest and revision the node last wrote.
type viewState struct {
	Files map[string]viewStateEntry `json:"files"`
}

type viewStateEntry struct {
	SHA256 string `json:"sha256"`
	Rev    int64  `json:"rev"`
}

func readViewState(root *os.Root) (viewState, error) {
	var st viewState
	data, ok, err := readRootFile(root, viewStateFile)
	if err != nil || !ok {
		return viewState{Files: map[string]viewStateEntry{}}, err
	}
	if json.Unmarshal(data, &st) != nil || st.Files == nil {
		st.Files = map[string]viewStateEntry{} // a damaged state file: every existing file then counts as hand-edited
	}
	return st, nil
}

// materializeActive writes content to the active file unless it already holds it. When the file on disk is not what
// the node last wrote there, it is kept first as a backup.
func materializeActive(path string, content []byte, digest string, rev int64, now time.Time, res *assistantwire.ViewMaterializeResponse) error {
	root, name, err := viewRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	st, err := readViewState(root)
	if err != nil {
		return err
	}
	old, exists, err := readRootFile(root, name)
	if err != nil {
		return err
	}
	if exists {
		sum := sha256.Sum256(old)
		onDisk := hex.EncodeToString(sum[:])
		if onDisk == digest {
			if st.Files[name].SHA256 != digest {
				st.Files[name] = viewStateEntry{SHA256: digest, Rev: rev}
				return writeViewState(root, st)
			}
			return nil
		}
		if st.Files[name].SHA256 != onDisk {
			backup := name + ".manual-conflict-" + now.Format(viewBackupStamp) + ".bak"
			if err := atomicRootWrite(root, backup, old); err != nil {
				return err
			}
			if err := pruneViewBackups(root, name); err != nil {
				return err
			}
			res.ManualEditOverwritten, res.BackupPath = true, backup
		}
	}
	if err := atomicRootWrite(root, name, content); err != nil {
		return err
	}
	res.ActiveWritten = true
	st.Files[name] = viewStateEntry{SHA256: digest, Rev: rev}
	return writeViewState(root, st)
}

func writeViewState(root *os.Root, st viewState) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return atomicRootWrite(root, viewStateFile, append(data, '\n'))
}

// isViewBackup says whether file is one of name's hand-edit backups: exactly name, the marker, a stamp in
// viewBackupStamp's layout and ".bak". Nothing looser, so no other file is ever pruned.
func isViewBackup(name, file string) bool {
	prefix := name + ".manual-conflict-"
	if !strings.HasPrefix(file, prefix) || !strings.HasSuffix(file, ".bak") {
		return false
	}
	stamp := strings.TrimSuffix(strings.TrimPrefix(file, prefix), ".bak")
	_, err := time.Parse(viewBackupStamp, stamp)
	return err == nil && len(stamp) == len(viewBackupStamp)
}

// pruneViewBackups removes name's oldest backups beyond viewBackupsKept.
func pruneViewBackups(root *os.Root, name string) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return err
	}
	var backups []string
	for _, e := range entries {
		if e.Type().IsRegular() && isViewBackup(name, e.Name()) {
			backups = append(backups, e.Name())
		}
	}
	slices.Sort(backups) // the stamp sorts by time
	for len(backups) > viewBackupsKept {
		if err := root.Remove(backups[0]); err != nil {
			return err
		}
		backups = backups[1:]
	}
	return nil
}

// atomicRootWrite replaces name in root with data: a temporary file in the same folder, synced, mode 0644, renamed
// over name, and the folder synced.
func atomicRootWrite(root *os.Root, name string, data []byte) error {
	var rnd [6]byte
	_, _ = rand.Read(rnd[:])
	tmp := "." + name + ".tmp-" + hex.EncodeToString(rnd[:])
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = root.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := root.Chmod(tmp, 0o644); err != nil { // the umask may have narrowed it
		return err
	}
	if err := root.Rename(tmp, name); err != nil {
		return err
	}
	ok = true
	if d, err := root.Open("."); err == nil {
		_ = d.Sync() // persist the rename; not every platform syncs a folder
		d.Close()
	}
	return nil
}

// materializeHistory replaces the managed region of the history file with md, keeping every byte outside it. A file
// without the region gets one at its top, its earlier content kept below the legacy marker; a missing file is made
// with only the region. It reports whether the file changed.
func materializeHistory(path, md string) (bool, error) {
	root, name, err := viewRoot(path)
	if err != nil {
		return false, err
	}
	defer root.Close()
	old, exists, err := readRootFile(root, name)
	if err != nil {
		return false, err
	}
	next := spliceManagedHistory(old, exists, md)
	if exists && bytes.Equal(old, next) {
		return false, nil
	}
	return true, atomicRootWrite(root, name, next)
}

// spliceManagedHistory is the history file's next content (materializeHistory).
func spliceManagedHistory(old []byte, exists bool, md string) []byte {
	body := md
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	block := viewHistoryStart + "\n" + body + viewHistoryEnd
	if !exists {
		return []byte(block + "\n")
	}
	start := bytes.Index(old, []byte(viewHistoryStart))
	if start >= 0 {
		rel := bytes.Index(old[start:], []byte(viewHistoryEnd))
		if rel >= 0 {
			end := start + rel + len(viewHistoryEnd)
			out := make([]byte, 0, len(old)+len(block))
			out = append(out, old[:start]...)
			out = append(out, block...)
			return append(out, old[end:]...)
		}
	}
	// No complete region: put one on top and keep the whole file below the legacy marker.
	out := make([]byte, 0, len(old)+len(block)+len(viewLegacyHistory)+3)
	out = append(out, block+"\n\n"+viewLegacyHistory+"\n"...)
	return append(out, old...)
}

// viewGitCommit commits exactly files when their folder is in a git work tree and they differ from HEAD: nothing else
// in the work tree is staged or committed (git commit --only). It returns the new commit, or "" when there was
// nothing to commit or no repository; on an error, the step that failed.
func viewGitCommit(ctx context.Context, files []string, slug string, rev int64, reason string) (string, assistantwire.ViewGitFailure, error) {
	dir := filepath.Dir(files[0])
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", nil // not in a work tree: nothing to commit
	}
	top = strings.TrimSpace(top)
	var rels []string
	for _, f := range files {
		if r, err := filepath.EvalSymlinks(filepath.Dir(f)); err == nil {
			f = filepath.Join(r, filepath.Base(f))
		}
		rel, err := filepath.Rel(top, f)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue // a history file outside this work tree
		}
		rels = append(rels, filepath.ToSlash(rel))
	}
	if len(rels) == 0 {
		return "", "", nil
	}
	args := append([]string{"add", "--"}, rels...)
	if _, err := git(ctx, top, args...); err != nil {
		return "", assistantwire.ViewGitStageFailed, err
	}
	args = append([]string{"diff", "--cached", "--quiet", "--"}, rels...)
	if _, err := git(ctx, top, args...); err == nil {
		return "", "", nil // staged the same as HEAD: no change to commit
	}
	msg := fmt.Sprintf("chore(view): sync %s rev %d", viewOneLine(slug, 80), rev)
	if r := viewOneLine(reason, 120); r != "" {
		msg += " (" + r + ")"
	}
	args = append([]string{"commit", "--only", "-m", msg, "--"}, rels...)
	if _, err := git(ctx, top, args...); err != nil {
		return "", assistantwire.ViewGitCommitFailed, err
	}
	sha, err := git(ctx, top, "rev-parse", "HEAD")
	if err != nil {
		return "", assistantwire.ViewGitHeadUnread, err
	}
	return strings.TrimSpace(sha), "", nil
}

// viewOneLine is s on one line, without control characters, at most max runes.
func viewOneLine(s string, max int) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }), " ")
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}
