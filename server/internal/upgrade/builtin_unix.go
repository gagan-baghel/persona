//go:build unix

package upgrade

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/nwverse/persona/server/internal/managerconf"
	"golang.org/x/sys/unix"
)

// WaitBuiltinStopped waits for the old service and its workers to exit. While the intent is active, a restarted
// service takes the same lock before checking AdmitBuiltin, so it cannot replace a stopped writer during backup.
func (s InstallState) WaitBuiltinStopped(ctx context.Context) error {
	lock, err := os.OpenFile(managerconf.BuiltinServiceLock(s.home), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lock.Close()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if !errors.Is(err, unix.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
