//go:build windows

package node

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
	"golang.org/x/sys/windows"
)

func assertReadonlyStandbyClosed(t *testing.T, c net.Conn, request string) {
	t.Helper()
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = c.Write([]byte(request + "\n"))
	var b [1]byte
	n, err := c.Read(b[:])
	if n != 0 || err == nil || os.IsTimeout(err) {
		t.Fatalf("standby did not close the restricted connection: n=%d err=%v", n, err)
	}
}

func TestReadonlyStandbyTokenGatePrecedesAllProtocols(t *testing.T) {
	original := readonlyPeerRestrictedSIDs
	t.Cleanup(func() { readonlyPeerRestrictedSIDs = original })
	for _, tc := range []struct {
		name string
		sids []string
		err  error
	}{
		{"unrestricted", nil, nil},
		{"readonly", []string{"S-1-5-21-100-200-300-400"}, nil},
		{"unknown", []string{"S-1-5-21-9-8-7-6"}, nil},
		{"token query failed", nil, errors.New("token unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			readonlyPeerRestrictedSIDs = func(int) ([]string, error) { return tc.sids, tc.err }
			s := newStandby(nil, t.Logf)
			ln, err := net.Listen("unix", filepath.Join(readonlySocketTestDir(t), "standby.sock"))
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			requests := []string{`{"kind":"ping"}`}
			if len(tc.sids) > 0 || tc.err != nil {
				requests = append(requests, `{"kind":"hook"}`, `{"kind":"bundle_update.prepare"}`, "GET / HTTP/1.1")
			}
			for _, request := range requests {
				go func() {
					c, err := ln.Accept()
					if err == nil {
						s.serve(t.Context(), c)
					}
				}()
				c, err := net.Dial("unix", ln.Addr().String())
				if err != nil {
					t.Fatal(err)
				}
				if len(tc.sids) > 0 || tc.err != nil {
					assertReadonlyStandbyClosed(t, c, request)
					continue
				}
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				_, _ = c.Write([]byte(request + "\n"))
				line, err := bufio.NewReader(c).ReadBytes('\n')
				c.Close()
				if err != nil || !strings.Contains(string(line), `"standby":true`) {
					t.Fatalf("ordinary standby protocol changed: %s %v", line, err)
				}
			}
		})
	}
}

func TestReadonlyStandbyUnknownPeerFailsClosed(t *testing.T) {
	server, client := net.Pipe()
	go newStandby(nil, t.Logf).serve(t.Context(), server)
	assertReadonlyStandbyClosed(t, client, `{"kind":"bundle_update.prepare"}`)
}

func TestReadonlyStandbyRetainedSocketDeniesRestrictedToken(t *testing.T) {
	dir := readonlySocketTestDir(t)
	t.Setenv("PERSONA_HOME", dir)
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	tr, err := OpenResidentTransport(ctx, DefaultLocalConfig())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.Close)
	config := tr.config
	s := newStandby(nil, t.Logf)
	rh := NewRuntimeHost("test", config.DataDir, config.RuntimePath)
	_, stop := tr.sockets.startLocal(ctx, config, rh, s, t.Logf)
	t.Cleanup(stop)
	path := nodeclient.SocketPath()
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	cap, _ := windows.StringToSid("S-1-5-21-100-200-300-400")
	group, _ := windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	if err := grantReadonlySocketData(path, cap, group); err != nil {
		t.Fatal(err)
	}
	original := readonlyPeerRestrictedSIDs
	t.Cleanup(func() { readonlyPeerRestrictedSIDs = original })
	readonlyPeerRestrictedSIDs = func(int) ([]string, error) { return []string{cap.String()}, nil }
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	assertReadonlyStandbyClosed(t, c, `{"kind":"bundle_update.prepare"}`)
	readonlyPeerRestrictedSIDs = original
	c, err = net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	_, _ = c.Write([]byte("{\"kind\":\"ping\"}\n"))
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil || !strings.Contains(string(line), `"standby":true`) {
		t.Fatalf("normal handover protocol changed: %s %v", line, err)
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("standby replaced the capability-bearing socket")
	}
}
