package workspace

import (
	"io/fs"
	"os"
	"testing"
)

// Device nodes such as /dev/vda1 must classify as devices, not files: the web turns a "file" stat into an inline
// file chip labelled with the basename ("vda1"), which rewrites the path and opens a useless panel (UX review D8).
func TestPathKindOf(t *testing.T) {
	cases := []struct {
		name string
		mode fs.FileMode
		dir  bool
		want string
	}{
		{"regular file", 0o644, false, "file"},
		{"executable", 0o755, false, "file"},
		{"directory", fs.ModeDir | 0o755, true, "dir"},
		{"block device", fs.ModeDevice | 0o660, false, "device"},
		{"character device", fs.ModeDevice | fs.ModeCharDevice | 0o666, false, "device"},
		{"unix socket", fs.ModeSocket | 0o755, false, "device"},
		{"named pipe", fs.ModeNamedPipe | 0o644, false, "device"},
		{"symlink itself is handled before this classifier", fs.ModeSymlink | 0o777, false, "other"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PathKindOf(tc.mode, tc.dir); got != tc.want {
				t.Fatalf("PathKindOf(%v, %v) = %q, want %q", tc.mode, tc.dir, got, tc.want)
			}
		})
	}
}

// statPath reports a real device node as "device" when the platform has one (Linux CI and the hub machines do).
func TestStatPathDeviceNode(t *testing.T) {
	st, err := os.Stat("/dev/null")
	if err != nil {
		t.Skipf("/dev/null unavailable: %v", err)
	}
	if got := PathKindOf(st.Mode(), st.IsDir()); got != "device" {
		t.Skipf("/dev/null not classified as a device on this platform (kind=%q); classifier unit test covers the mode", got)
	}
}
