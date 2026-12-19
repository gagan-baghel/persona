//go:build windows

package link

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

func runLockHeld(f *os.File) bool {
	var first [1]byte
	_, err := f.ReadAt(first[:], 0)
	return errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// lockFile takes an exclusive lock until the descriptor closes and reports ErrLocked on contention.
func lockFile(f *os.File, wait bool) error {
	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !wait {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err := windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrLocked
	}
	return err
}

func sshProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW}
}

// WatchPokes dispatches coalesced auto-reset events until ctx ends.
func WatchPokes(ctx context.Context, path string, check, redial func()) error {
	var handles []windows.Handle
	closeHandles := func(owned []windows.Handle) {
		for _, h := range owned {
			_ = windows.CloseHandle(h)
		}
	}
	// On startup failure the caller still owns every handle opened so far.
	defer func() { closeHandles(handles) }()

	for _, kind := range []string{PokeCheck, PokeRedial} {
		name, err := windows.UTF16PtrFromString(PokeEventName(path, kind))
		if err != nil {
			return err
		}
		h, err := windows.CreateEvent(nil, 0, 0, name)
		if err != nil {
			return fmt.Errorf("event %s: %w", kind, err)
		}
		handles = append(handles, h)
	}
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return err
	}
	handles = append(handles, stop)
	owned := handles
	handles = nil // transfer complete; the watcher closes all handles after the cancellation callback
	signaled := make(chan struct{})
	cancel := context.AfterFunc(ctx, func() { windows.SetEvent(stop); close(signaled) })
	go func() {
		defer func() {
			if !cancel() {
				<-signaled
			}
			closeHandles(owned)
		}()
		for {
			r, err := windows.WaitForMultipleObjects(owned, false, windows.INFINITE)
			if err != nil {
				return
			}
			switch r - windows.WAIT_OBJECT_0 {
			case 0:
				check()
			case 1:
				redial()
			default:
				return
			}
		}
	}()
	return nil
}

// Poke sets the event of kind for the persona-link of the link.json at path; an error when none is running there.
func Poke(path, kind string) error {
	name, err := windows.UTF16PtrFromString(PokeEventName(path, kind))
	if err != nil {
		return err
	}
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, name)
	if err != nil {
		return fmt.Errorf("no Persona Link is running to poke: %w", err)
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}
