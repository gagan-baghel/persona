package local

import (
	"context"
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

const platformSupportsCowClone = true

// platformCloneEntry clones with clonefileat(2): on APFS a whole folder tree in one call, sharing every block with the
// source until either side writes. CLONE_NOFOLLOW clones a link at name as the link, never what it points at.
// Another volume or a file system without clones (HFS+, a network share) is errCloneUnsupported; clonefile makes
// nothing in that case.
func platformCloneEntry(_ context.Context, srcDir, destDir, name string) error {
	s, err := os.Open(srcDir)
	if err != nil {
		return err
	}
	defer s.Close()
	d, err := os.Open(destDir)
	if err != nil {
		return err
	}
	defer d.Close()
	err = unix.Clonefileat(int(s.Fd()), name, int(d.Fd()), name, unix.CLONE_NOFOLLOW)
	if errors.Is(err, unix.ENOTSUP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.EOPNOTSUPP) {
		return errCloneUnsupported
	}
	return err
}

func platformCloneRegularFile(ctx context.Context, srcDir, destDir, name string) error {
	return platformCloneEntry(ctx, srcDir, destDir, name)
}
