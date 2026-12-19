//go:build unix

package node

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/nodeclient"
)

func TestArchiveServeLeavesOuterHomeSocketsAlone(t *testing.T) {
	shortHome(t)
	const reply = "outer home\n"
	before := make(map[string]os.FileInfo)
	for _, path := range []string{nodeclient.SocketPath(), RuntimeSocketPath()} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				_, _ = io.WriteString(c, reply)
				_ = c.Close()
			}
		}()
		before[path], err = os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("archive serve", TestNodeServeClosesArchiveStreamsOnExit)
	for path, file := range before {
		if after, err := os.Lstat(path); err != nil || !os.SameFile(file, after) {
			t.Errorf("outer socket %s changed: %v", path, err)
		}
		c, err := net.DialTimeout("unix", path, time.Second)
		if err != nil {
			t.Error(err)
			continue
		}
		_ = c.SetReadDeadline(time.Now().Add(time.Second))
		got, err := io.ReadAll(c)
		_ = c.Close()
		if err != nil || string(got) != reply {
			t.Errorf("outer socket %s replied %q, %v", path, got, err)
		}
	}
}
