//go:build windows

package commandgate

import "os"

func notifyReloadSignals(chan<- os.Signal) {}
