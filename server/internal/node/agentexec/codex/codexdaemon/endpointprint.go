package codexdaemon

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// EndpointPrint fingerprints a Unix control endpoint for retry decisions: its
// directory and path, and for an alias (SocketPath) the link target and the
// target's directory, each as missing or its inode, mode and mtime. "" for any
// other endpoint scheme.
func EndpointPrint(endpoint string) string {
	path, ok := strings.CutPrefix(endpoint, "unix://")
	if !ok || path == "" {
		return ""
	}
	var b strings.Builder
	look := func(p string) {
		st, err := os.Lstat(p)
		if err != nil {
			b.WriteString("-|")
			return
		}
		b.WriteString(strconv.FormatUint(fileInode(st), 10))
		b.WriteByte('/')
		b.WriteString(strconv.FormatUint(uint64(st.Mode()), 8))
		b.WriteByte('/')
		b.WriteString(strconv.FormatInt(st.ModTime().UnixNano(), 10))
		b.WriteByte('|')
	}
	look(filepath.Dir(path))
	look(path)
	if target, err := os.Readlink(path); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		b.WriteString(target)
		b.WriteByte('|')
		look(filepath.Dir(target))
		look(target)
	}
	return b.String()
}
