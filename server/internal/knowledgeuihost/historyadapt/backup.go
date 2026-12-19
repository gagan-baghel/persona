// Package historyadapt binds the history driver to host services and backs up
// the open archive before a run. Only the host walks or prunes KB backups.
//
//persona:layer application
package historyadapt

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	driver "github.com/nwverse/persona/server/extensions/knowledge-history"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

const historyBackupsKept = 3

// historyBackupDir is where the data directory's backups go: kb-backups beside it.
func historyBackupDir(data string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(data)), "kb-backups")
}

var historyBackupName = lazyre.New(`^kb-(\d{14})(?:-(\d+))?\.tar\.gz$`)

// backupKB archives the data directory into kb-backups/kb-YYYYMMDDHHMMSS.tar.gz (UTC; written to a temporary name
// and renamed, 0600, the directory 0700), leaving out every attachments/ directory (never rewritten by the import, and
// it can be tens of gigabytes), the search index (.search/, worked out from the files and built again where they are
// restored), the lock files and anything that is not a regular file or a directory. Then only the newest
// historyBackupsKept are kept.
func backupKB(data string, now time.Time) (string, error) {
	data = filepath.Clean(data)
	dir := historyBackupDir(data)
	// A data directory that is a link is walked where it leads (WalkDir would not follow it, and archive nothing).
	root, err := filepath.EvalSymlinks(data)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	stamp := now.UTC().Format("20060102150405")
	name := "kb-" + stamp + ".tar.gz"
	for i := 2; ; i++ { // two runs in one second: kb-<stamp>-2.tar.gz
		if _, err := os.Lstat(filepath.Join(dir, name)); errors.Is(err, fs.ErrNotExist) {
			break
		}
		name = fmt.Sprintf("kb-%s-%d.tar.gz", stamp, i)
	}
	f, err := os.CreateTemp(dir, ".kb-*.tar.gz.tmp")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	fail := func(err error) (string, error) {
		f.Close()
		_ = os.Remove(tmp)
		return "", err
	}
	if err := f.Chmod(0o600); err != nil {
		return fail(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	base := filepath.Base(data)
	files := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) { // went while the walk was on
				return nil
			}
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if rel == "." {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if d.IsDir() && (d.Name() == "attachments" || d.Name() == driver.MediaStagingDirName || slash == kbwire.SearchIndexDir) {
			return filepath.SkipDir
		}
		if slash == ".lock" || slash == driver.HistoryDirName+"/"+driver.HistoryLockName {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return nil // links, sockets: not followed, not kept
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = base + "/" + slash
		if info.IsDir() {
			hdr.Name += "/"
			return tw.WriteHeader(hdr)
		}
		src, err := os.Open(p)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		defer src.Close()
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		// A file that grows while it is read is cut at the size its header says.
		_, err = io.Copy(tw, io.LimitReader(src, hdr.Size))
		files++
		return err
	})
	if err == nil && files == 0 { // the import's own plan is there at least: an empty backup is a backup of nothing
		err = errors.New("the backup found no file to keep")
	}
	if err != nil {
		return fail(err)
	}
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := gz.Close(); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	path := filepath.Join(dir, name)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	_, err = pruneKBBackups(dir, historyBackupsKept)
	return path, err
}

// pruneKBBackups deletes all but the newest keep backups in dir, by the time in their names: only regular files named
// kb-YYYYMMDDHHMMSS[-n].tar.gz, never anything else. It returns the names it deleted.
func pruneKBBackups(dir string, keep int) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type backup struct {
		name  string
		stamp string
		n     int
	}
	var list []backup
	for _, e := range entries {
		m := historyBackupName.FindStringSubmatch(e.Name())
		if m == nil || !e.Type().IsRegular() {
			continue
		}
		if _, err := time.Parse("20060102150405", m[1]); err != nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		list = append(list, backup{e.Name(), m[1], n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].stamp != list[j].stamp {
			return list[i].stamp > list[j].stamp
		}
		return list[i].n > list[j].n
	})
	var deleted []string
	for _, b := range list[min(keep, len(list)):] {
		if err := os.Remove(filepath.Join(dir, b.name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return deleted, err
		}
		deleted = append(deleted, b.name)
	}
	return deleted, nil
}
