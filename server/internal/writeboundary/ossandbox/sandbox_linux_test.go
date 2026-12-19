//go:build linux

package ossandbox

import (
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestLandlockAppliesToProcessAndChild(t *testing.T) {
	if entry := slices.Index(os.Args, Command); entry >= 0 {
		t.Fatal(Run(os.Args[entry+1:]))
	}
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	if errno != 0 || abi < 3 {
		t.Skipf("requires Landlock ABI 3 or newer (ABI %d, %v)", abi, errno)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exerciseWriteSandbox(t, func(roots []string) ([]string, error) {
		prefix, err := Prefix(self, roots)
		if err != nil {
			return nil, err
		}
		return append([]string{self, "-test.run=^TestLandlockAppliesToProcessAndChild$", "--"}, prefix[1:]...), nil
	})
}
