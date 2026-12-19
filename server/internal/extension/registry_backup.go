package extension

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Snapshots of an extension's data directory taken before the hub upgrades it by itself (docs/extensions/extensions.md
// "Auto-upgrade", "Backup before an upgrade"): <dir>/backups/<storage key>/<UTC time>-<version>.tar.gz, the newest
// BackupsKept of them. An uninstall that does not keep the data removes them with it.

// BackupsKept is how many snapshots of one extension's data are kept.
const BackupsKept = 3

// DataCacheDir is the top-level data entry reserved for rebuildable cache files and skipped by upgrade snapshots.
const DataCacheDir = "cache"

const backupSuffix = ".tar.gz"

// StorageKeyOf is the stable key of extension id's directories and rows (its id when it is not installed).
func (r *Registry) StorageKeyOf(id string) string { return r.storageKey(id) }

// BackupDir is where the snapshots of extension id's data are kept.
func (r *Registry) BackupDir(id string) string {
	return filepath.Join(r.dir, "backups", r.storageKey(id))
}

// Backups are the snapshots of id's data, newest first.
func (r *Registry) Backups(id string) []string {
	dir := r.BackupDir(id)
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), backupSuffix) {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	slices.Sort(out)
	slices.Reverse(out)
	return out
}

// BackupData snapshots id's data directory for version, skipping DataCacheDir. It keeps the newest BackupsKept and
// returns the archive path and its regular file count. Without a data directory it returns an empty path and no
// error. Nothing is left behind when it fails.
func (r *Registry) BackupData(id, version string) (path string, files int, err error) {
	src := r.DataDir(id)
	if info, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
		return "", 0, nil
	} else if err != nil {
		return "", 0, err
	} else if !info.IsDir() {
		return "", 0, fmt.Errorf("%s is not a directory", src)
	}
	dir := r.BackupDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", 0, err
	}
	name := r.now().UTC().Format("20060102T150405.000000000Z") + "-" + safeVersion(version) + backupSuffix
	tmp, err := os.CreateTemp(dir, ".partial-*")
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone once renamed
	files, err = writeTarGz(tmp, src)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", 0, err
	}
	path = filepath.Join(dir, name)
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", 0, err
	}
	r.pruneBackups(id)
	return path, files, nil
}

// pruneBackups deletes all but the newest BackupsKept snapshots of id's data.
func (r *Registry) pruneBackups(id string) {
	all := r.Backups(id)
	for _, old := range all[min(len(all), BackupsKept):] {
		_ = os.Remove(old)
	}
}

// RestoreData replaces id's data directory with the contents of backup, one of BackupData's archives. It tries to
// carry over the current cache directory when the archive has no top-level cache entry. The program of id must be
// stopped. An empty backup (there was no data directory) removes the directory the newer version made.
func (r *Registry) RestoreData(id, backup string) error {
	dst := r.DataDir(id)
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	if backup == "" {
		return os.RemoveAll(dst)
	}
	if filepath.Dir(backup) != r.BackupDir(id) {
		return fmt.Errorf("backup %s is not one of %s", backup, id)
	}
	staged, err := os.MkdirTemp(parent, ".restore-"+filepath.Base(dst)+"-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(staged) }()
	if err := readTarGz(backup, staged); err != nil {
		return err
	}
	aside := staged + ".old"
	asideErr := os.Rename(dst, aside)
	if asideErr != nil && !errors.Is(asideErr, fs.ErrNotExist) {
		return asideErr
	}
	cacheMoved := asideErr == nil && moveDataCache(aside, staged)
	if err := os.Rename(staged, dst); err != nil {
		if cacheMoved {
			moveDataCache(staged, aside)
		}
		if asideErr == nil {
			return errors.Join(err, os.Rename(aside, dst))
		}
		return err
	}
	return os.RemoveAll(aside)
}

// moveDataCache carries over a real cache directory when the destination has no cache entry.
func moveDataCache(from, to string) bool {
	dst := filepath.Join(to, DataCacheDir)
	if _, err := os.Lstat(dst); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if info, err := os.Lstat(from); err != nil || !info.IsDir() {
		return false
	}
	src := filepath.Join(from, DataCacheDir)
	if info, err := os.Lstat(src); err != nil || !info.IsDir() {
		return false
	}
	// Cache is rebuildable. If this rename fails, continue with the data directory swap.
	return os.Rename(src, dst) == nil
}

// safeVersion is version as part of a file name.
func safeVersion(v string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			return r
		}
		return '_'
	}, v)
}

// writeTarGz archives directories, regular files and symbolic links under root, excluding DataCacheDir at the top level.
func writeTarGz(w io.Writer, root string) (files int, err error) {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == "." {
			return err
		}
		if rel == DataCacheDir {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		link := ""
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			if link, err = os.Readlink(path); err != nil {
				return err
			}
		case info.IsDir(), info.Mode().IsRegular():
		default:
			return nil // sockets, pipes: nothing to keep
		}
		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			hdr.Name += "/"
		}
		hdr.Uname, hdr.Gname = "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if _, err := io.CopyN(tw, f, info.Size()); err != nil {
			return err
		}
		files++
		return nil
	})
	if cerr := tw.Close(); err == nil {
		err = cerr
	}
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	return files, err
}

const (
	backupMostBytes = 1 << 30 // unpacked backup byte cap (matching toolMostBytes)
	backupMostFiles = 100000  // unpacked backup entry cap (matching toolMostFiles)
)

// readTarGz unpacks the archive at path into the empty directory dst. Names and symlink targets that would leave dst
// are refused, extraction is bounded in bytes and entries, links are made last inside os.OpenRoot, and the gzip
// CRC32/ISIZE trailer is verified before returning.
func readTarGz(path, dst string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	b := &budget{maxBytes: backupMostBytes, maxFiles: backupMostFiles}
	br := &boundedReader{r: gz, rem: tarStreamLimit(b)}
	tr := tar.NewReader(br)
	root, err := os.OpenRoot(dst)
	if err != nil {
		return err
	}
	defer root.Close()
	type link struct{ rel, to string }
	var links []link
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			if br.exceeded {
				return errStreamLimit
			}
			// tar.Reader stops at the two zero-block EOF marker before gzip.Reader hits EOF,
			// so drain bounded trailing padding to force gzip CRC32/ISIZE trailer verification
			// without allowing a post-EOF decompression bomb.
			const maxTrailerPad = 1 << 20
			n, derr := io.Copy(io.Discard, io.LimitReader(gz, maxTrailerPad+1))
			if derr != nil {
				return derr
			}
			if n > maxTrailerPad {
				return errStreamLimit
			}
			if err := gz.Close(); err != nil {
				return err
			}
			break
		}
		if err != nil {
			if br.exceeded {
				return errStreamLimit
			}
			return err
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeXHeader {
			if err := b.take(hdr.Size); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(hdr.Name, "/") {
			return fmt.Errorf("backup entry %q leaves the data directory", hdr.Name)
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(hdr.Name, "./"), "/")
		if !inside(rel) {
			return fmt.Errorf("backup entry %q leaves the data directory", hdr.Name)
		}
		name := filepath.FromSlash(rel)
		mode := fs.FileMode(hdr.Mode).Perm()
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := b.take(0); err != nil {
				return err
			}
			if err := root.MkdirAll(name, mode|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := b.take(hdr.Size); err != nil {
				return err
			}
			if dir := filepath.Dir(name); dir != "." {
				if err := root.MkdirAll(dir, 0o700); err != nil {
					return err
				}
			}
			out, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			n, err := io.Copy(out, io.LimitReader(tr, hdr.Size+1))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				if br.exceeded {
					return errStreamLimit
				}
				return err
			}
			if n != hdr.Size {
				return fmt.Errorf("backup entry %q size mismatch", hdr.Name)
			}
		case tar.TypeSymlink:
			if err := b.take(0); err != nil {
				return err
			}
			if !linkInside(rel, hdr.Linkname) {
				return fmt.Errorf("backup entry %q leaves the data directory", hdr.Name)
			}
			links = append(links, link{rel: name, to: hdr.Linkname})
		default:
			return fmt.Errorf("backup entry %q: unexpected type %c", hdr.Name, hdr.Typeflag)
		}
	}
	for _, l := range links {
		for _, other := range links { // a link under another link would be made through it
			if strings.HasPrefix(l.rel, other.rel+string(filepath.Separator)) {
				return fmt.Errorf("backup entry %q is under a link", l.rel)
			}
		}
		if dir := filepath.Dir(l.rel); dir != "." {
			if err := root.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
		if err := root.Symlink(l.to, l.rel); err != nil {
			return err
		}
	}
	for _, l := range links {
		if _, err := root.Stat(l.rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("backup entry %q leaves the data directory", filepath.ToSlash(l.rel))
		}
	}
	return nil
}
