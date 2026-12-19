//go:build linux

package netaddr

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// A truncated netlink datagram triggers a fresh dump with the larger receive buffer.
const (
	receiveBuffer      = 64 << 10
	retryReceiveBuffer = 1 << 20
)

// The nonblocking file uses Go's poller, so Close interrupts an idle receive.
type routeSocket struct {
	file *os.File
	raw  syscall.RawConn
}

func openRouteSocket(groups uint32) (*routeSocket, error) {
	fd, err := syscall.Socket(syscall.AF_NETLINK, syscall.SOCK_RAW|syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK, syscall.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	if err := syscall.Bind(fd, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK, Groups: groups}); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "netaddr-netlink")
	raw, err := file.SyscallConn()
	if err != nil {
		file.Close()
		return nil, err
	}
	return &routeSocket{file, raw}, nil
}

// pollRoute repeats interrupted syscalls and lets the network poller wait on EAGAIN.
func pollRoute(poll func(func(uintptr) bool) error, call func(int) error) error {
	var err error
	if pollErr := poll(func(fd uintptr) bool {
		for {
			err = call(int(fd))
			if err != syscall.EINTR {
				return err != syscall.EAGAIN
			}
		}
	}); pollErr != nil {
		return pollErr
	}
	return err
}

func (s *routeSocket) send(data []byte) error {
	return pollRoute(s.raw.Write, func(fd int) error {
		return syscall.Sendto(fd, data, 0, &syscall.SockaddrNetlink{Family: syscall.AF_NETLINK})
	})
}

func (s *routeSocket) receive(buf []byte) ([]byte, error) {
	var n, flags int
	var sender syscall.Sockaddr
	err := pollRoute(s.raw.Read, func(fd int) error {
		var err error
		n, _, flags, sender, err = syscall.Recvmsg(fd, buf, nil, 0)
		return err
	})
	if err != nil {
		return nil, err
	}
	if flags&syscall.MSG_TRUNC != 0 {
		return nil, errDumpInterrupted
	}
	source, ok := sender.(*syscall.SockaddrNetlink)
	if !ok || source.Pid != 0 {
		return nil, errors.New("netaddr: non-kernel netlink sender")
	}
	return buf[:n], nil
}

// List reads interface flags, scope and lifetimes from a complete RTM_GETADDR dump.
func List() ([]Addr, error) {
	return retryDump(receiveBuffer, retryReceiveBuffer, syscall.ENOBUFS, listLinux)
}

func listLinux(size int) ([]Addr, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("netaddr: interfaces: %w", err)
	}
	byIndex := make(map[int]localInterface, len(interfaces))
	for _, iface := range interfaces {
		byIndex[iface.Index] = localInterface{iface.Name, iface.Flags, virtualInterface(iface.Name, filepath.EvalSymlinks)}
	}
	socket, err := openRouteSocket(0)
	if err != nil {
		return nil, fmt.Errorf("netaddr: open address dump: %w", err)
	}
	defer socket.file.Close()

	if err := socket.file.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return nil, err
	}
	request := make([]byte, 24)
	binary.NativeEndian.PutUint32(request[:4], uint32(len(request)))
	binary.NativeEndian.PutUint16(request[4:6], syscall.RTM_GETADDR)
	binary.NativeEndian.PutUint16(request[6:8], syscall.NLM_F_REQUEST|syscall.NLM_F_DUMP)
	binary.NativeEndian.PutUint32(request[8:12], 1)
	if err := socket.send(request); err != nil {
		return nil, fmt.Errorf("netaddr: request addresses: %w", err)
	}
	buf := make([]byte, size)
	return readSnapshot(func() ([]byte, error) { return socket.receive(buf) }, binary.NativeEndian, byIndex)
}

func watchEvents(ctx context.Context) <-chan struct{} {
	// Link notifications cover UP/down changes as well as address updates.
	const groups = 1 | 0x10 | 0x100 // RTMGRP_LINK | IPV4_IFADDR | IPV6_IFADDR
	socket, err := openRouteSocket(groups)
	if err != nil {
		return nil
	}
	out := make(chan struct{}, 1)
	go func() {
		defer close(out)
		defer socket.file.Close()
		stop := context.AfterFunc(ctx, func() { socket.file.Close() })
		defer stop()
		buf := make([]byte, receiveBuffer)
		for ctx.Err() == nil {
			data, err := socket.receive(buf)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				notify(out)
				if errors.Is(err, syscall.ENOBUFS) || errors.Is(err, errDumpInterrupted) {
					continue
				}
				return // Periodic snapshots continue even if the subscription fails.
			}
			if addressChange(data, binary.NativeEndian) {
				notify(out)
			}
		}
	}()
	return out
}
