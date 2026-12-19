package tunnel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tailscale/tailcat"
)

type discardConn struct{ net.Conn }

func (discardConn) Write(p []byte) (int, error) { return len(p), nil }

func BenchmarkUploadFrame(b *testing.B) {
	const reply = "{\"ok\":true}\n"
	var source strings.Reader
	reader := bufio.NewReader(&source)
	for b.Loop() {
		source.Reset(reply)
		reader.Reset(&source)
		if _, err := readLineLimited(reader, maxHeaderBytes); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUploadCopy(b *testing.B) {
	body := bytes.Repeat([]byte("hello world"), 4096)
	header := uploadHeader{int64(len(body)), strings.Repeat("0", 64)}
	var reader bytes.Reader
	b.SetBytes(header.Size)
	for b.Loop() {
		reader.Reset(body)
		if err := send(discardConn{}, header, &reader); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDialerPath(b *testing.B) {
	d := Dialer{newClient: func(tailcat.Addr) tunnelClient { return &fakeTunnelClient{} }}
	defer d.Close()
	for b.Loop() {
		if _, err := d.Path(context.Background(), "node"); err != nil {
			b.Fatal(err)
		}
	}
}

// Exercise the ordinary two-pass file source and the receiver's single-member acknowledgement.
func BenchmarkUploadFile(b *testing.B) {
	data := bytes.Repeat([]byte("hello world"), 4096)
	path := filepath.Join(b.TempDir(), "fixture")
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.Fatal(err)
	}
	b.SetBytes(int64(len(data)))
	for b.Loop() {
		client, peer := net.Pipe()
		done := make(chan error, 1)
		go func() {
			defer peer.Close()
			r := bufio.NewReader(peer)
			_, err := readLineLimited(r, maxHeaderBytes)
			if err == nil {
				var z *gzip.Reader
				z, err = gzip.NewReader(r)
				if err == nil {
					z.Multistream(false)
					_, err = io.Copy(io.Discard, z)
					z.Close()
				}
			}
			writeReply(peer, err)
			done <- err
		}()
		err := Upload(context.Background(), client, path)
		client.Close()
		if peerErr := <-done; err != nil || peerErr != nil {
			b.Fatalf("sender %v, receiver %v", err, peerErr)
		}
	}
}
