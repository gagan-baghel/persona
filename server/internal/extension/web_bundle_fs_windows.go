package extension

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func openUnlinkedPackageFile(root, rel string) (*os.File, error) {
	local, err := filepath.Localize(rel)
	if err != nil || !inside(rel) {
		return nil, errors.New("invalid package path")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	var prefix string
	var expected fs.FileInfo
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		prefix = filepath.Join(prefix, part)
		info, err := dir.Lstat(prefix)
		if err != nil {
			return nil, err
		}
		if i < len(parts)-1 && !info.IsDir() || i == len(parts)-1 && !info.Mode().IsRegular() {
			return nil, errors.New("package paths must lead to regular files without links")
		}
		expected = info
	}
	f, err := dir.Open(local)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	after, pathErr := dir.Lstat(local)
	if err != nil || pathErr != nil || !after.Mode().IsRegular() || !os.SameFile(info, after) || !os.SameFile(info, expected) {
		_ = f.Close()
		return nil, errors.New("package file changed while opening it")
	}
	return f, nil
}

func singlePackageLink(f *os.File, _ fs.FileInfo) bool {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	return err == nil && info.NumberOfLinks == 1
}
