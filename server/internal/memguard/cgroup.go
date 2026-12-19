package memguard

import (
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

// unlimitedV1 is the smallest value cgroup v1 reports for "no limit": it writes the largest page-aligned int64
// (9223372036854771712); anything this large is no limit on any real machine.
const unlimitedV1 = int64(1) << 60

// cgroupMemoryLimit is the tightest memory limit, in bytes, on the cgroup self names (the text of /proc/self/cgroup)
// and on each cgroup above it, as sysmon's cgroupPids walks the pids controller: a limit on a parent holds the process
// too. Under v2 ("0::/a/b") the files are memory.max below root; under v1 ("N:memory:/a/b") memory.limit_in_bytes
// below root/memory, and v1 wins when both are named (a hybrid host). In a container with its own cgroup namespace self
// names "/", and the walk reads the container's own limit at the root. False when no cgroup on the way has a limit
// (the host's root has none, and macOS has no such files).
func cgroupMemoryLimit(root string, self []byte, read func(string) ([]byte, error)) (int64, bool) {
	rel, base, file := "", "", ""
	for _, line := range strings.Split(string(self), "\n") {
		f := strings.SplitN(strings.TrimSpace(line), ":", 3)
		if len(f) != 3 {
			continue
		}
		if f[0] == "0" && f[1] == "" && base == "" {
			rel, base, file = f[2], root, "memory.max"
		}
		for _, c := range strings.Split(f[1], ",") {
			if c == "memory" {
				rel, base, file = f[2], filepath.Join(root, "memory"), "memory.limit_in_bytes"
			}
		}
	}
	if base == "" || !strings.HasPrefix(rel, "/") {
		return 0, false
	}
	best, found := int64(0), false
	for d := path.Clean(rel); ; d = path.Dir(d) {
		b, err := read(filepath.Join(base, d, file))
		if limit, ok := memoryLimitValue(b); err == nil && ok && (!found || limit < best) {
			best, found = limit, true
		}
		if d == "/" {
			break
		}
	}
	return best, found
}

// memoryLimitValue is a limit file's number of bytes; "max" (v2's no limit), v1's near-int64 no limit, zero, empty or
// nonsense is false.
func memoryLimitValue(b []byte) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n, err == nil && n > 0 && n < unlimitedV1
}
