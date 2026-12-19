//go:build windows

package netaddr

import (
	"context"
	"sync"

	"golang.org/x/sys/windows"
)

// Windows callback slots live for the process, so all Watch subscribers share one.
var (
	interfaceCallback = windows.NewCallback(onInterfaceChange)
	subscribersMu     sync.Mutex
	subscribers       = map[chan struct{}]bool{}
)

func onInterfaceChange(_, _ uintptr, _ uint32) uintptr {
	subscribersMu.Lock()
	defer subscribersMu.Unlock()
	for ch := range subscribers {
		notify(ch)
	}
	return 0
}

// watchEvents subscribes to both address families and falls back to polling on failure.
func watchEvents(ctx context.Context) <-chan struct{} {
	out := make(chan struct{}, 1)
	subscribersMu.Lock()
	subscribers[out] = true
	subscribersMu.Unlock()
	forget := func() {
		subscribersMu.Lock()
		delete(subscribers, out)
		subscribersMu.Unlock()
	}
	var handle windows.Handle
	if err := windows.NotifyIpInterfaceChange(windows.AF_UNSPEC, interfaceCallback, nil, false, &handle); err != nil {
		forget()
		return nil
	}
	context.AfterFunc(ctx, func() {
		_ = windows.CancelMibChangeNotify2(handle) // waits for a callback in flight
		forget()
	})
	return out
}
