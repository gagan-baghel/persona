//go:build unix

package hubedge

import (
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/nwverse/persona/server/internal/osproc"
)

func (e *edge) canRefresh() bool {
	return !e.o.ExternalSlots && e.startFile != nil && e.o.ExecEdge != nil && e.o.AdmitSwitch != nil
}

func (e *edge) refreshEdge(active *proc) error {
	if !e.canRefresh() || !active.confirmed.Load() || e.confirmBy != nil || e.rollback != nil {
		return errors.New("hub edge: refresh requires a confirmed local slot")
	}
	current, err := os.Stat(e.o.Binary)
	if err != nil {
		return err
	}
	if !os.SameFile(active.image, current) || os.SameFile(e.startFile, current) || os.SameFile(e.attempted, current) {
		return errors.New("hub edge: no new confirmed executable to load")
	}
	e.attempted = current
	if err := e.o.AdmitSwitch(Msg{Kind: KindDeploy, Binary: e.o.Binary}); err != nil {
		return fmt.Errorf("hub edge: refresh preflight: %w", err)
	}
	if err := e.checkIdle(active); err != nil {
		if errors.Is(err, ErrBusy) {
			e.attempted = nil
		}
		return err
	}
	if err := e.checkImage(); err != nil {
		return err
	}
	var files []*os.File
	for _, listener := range e.o.Listeners {
		socket, ok := listener.(interface{ File() (*os.File, error) })
		if !ok {
			closeFiles(files)
			return fmt.Errorf("hub edge: cannot inherit %s", listener.Addr())
		}
		file, err := socket.File()
		if err != nil {
			closeFiles(files)
			return err
		}
		files = append(files, file)
	}
	e.handoff = files
	return nil
}

func (e *edge) checkImage() error {
	current, err := os.Stat(e.o.Binary)
	if err != nil {
		return err
	}
	if !os.SameFile(e.attempted, current) || !e.attempted.ModTime().Equal(current.ModTime()) || e.attempted.Size() != current.Size() {
		return errors.New("hub edge: executable changed during refresh")
	}
	return nil
}

func (e *edge) execOrRecover() ([]net.Listener, error) {
	defer closeFiles(e.handoff)
	err := e.checkImage()
	if err == nil {
		err = e.o.ExecEdge(e.o.Binary, e.handoff)
	}
	e.o.Logf("hub edge: refresh failed: %v; restarting the confirmed slot", err)
	var listeners []net.Listener
	for _, file := range e.handoff {
		listener, err := osproc.FileListener(file)
		if err != nil {
			for _, opened := range listeners {
				_ = opened.Close()
			}
			return nil, fmt.Errorf("hub edge: reclaim listening socket: %w", err)
		}
		listeners = append(listeners, listener)
	}
	return listeners, nil
}

func closeFiles(files []*os.File) {
	for _, file := range files {
		_ = file.Close()
	}
}
