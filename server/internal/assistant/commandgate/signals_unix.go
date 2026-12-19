//go:build !windows

package commandgate

import (
	"os"
	"os/signal"
	"syscall"
)

func notifyReloadSignals(ch chan<- os.Signal) {
	signal.Notify(ch, syscall.SIGHUP)
}
