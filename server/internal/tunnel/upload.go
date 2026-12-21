package tunnel

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/nodeupdate"
	"github.com/nwverse/persona/server/internal/osproc"
	"github.com/nwverse/persona/server/internal/update"
)

// The upload protocol sends a JSON header and one gzip member; the node may reply before the upload completes.

// maxBinary bounds what an upload may write.
const maxBinary = 512 << 20

// maxHeaderBytes bounds a single JSON header or reply line on the upload connection.
const maxHeaderBytes = 16 << 10

var errLineTooLong = errors.New("line exceeds limit")

// readLineLimited keeps read-ahead in r and borrows the first fragment when it fits.
func readLineLimited(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var line []byte
	for {
		frag, err := r.ReadSlice('\n')
		size := len(line) + len(frag)
		if size > maxBytes {
			return nil, errLineTooLong
		}
		switch {
		case err == nil:
			if line == nil {
				return frag, nil
			}
			return append(line, frag...), nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, err
		case size == maxBytes:
			return nil, errLineTooLong
		}
		line = append(line, frag...)
	}
}

type uploadHeader struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type uploadReply struct {
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

// ServeUpload installs one binary at a time and calls done after the success reply.
func ServeUpload(ln net.Listener, exe string, done func()) { serveUpload(ln, exe, done, uploadIdle) }

func serveUpload(ln net.Listener, exe string, done func(), idle time.Duration) {
	var mu sync.Mutex // one at a time: two would race on the same file
	receive := func(r *bufio.Reader) error { return install(r, exe) }
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go receiveUpload(c, &mu, idle, receive, done)
	}
}

func receiveUpload(c net.Conn, mu *sync.Mutex, idle time.Duration, receive func(*bufio.Reader) error, done func()) {
	defer c.Close()
	if !mu.TryLock() {
		refuse(c, errors.New("another upload is in progress"))
		return
	}
	// A sliding idle deadline lets a slow transfer finish while freeing a stalled installer.
	if err := receive(bufio.NewReader(idleReader{c, idle})); err != nil {
		mu.Unlock() // A retry can start during the refusal's linger.
		refuse(c, err)
		return
	}
	defer mu.Unlock()
	_ = c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	writeReply(c, nil)
	if done != nil {
		closeWrite(c)
		time.Sleep(time.Second) // sleep-ok: let the final acknowledgement leave before process exit
		done()
	}
}

// uploadIdle: how long an upload may go without a byte arriving.
const uploadIdle = 60 * time.Second

// refuseLinger: how long a refused upload is still read before the connection closes.
const refuseLinger = 5 * time.Second

// Drain pending input after a refusal so a reset does not discard the error reply.
func refuse(c net.Conn, err error) {
	_ = c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	writeReply(c, err)
	closeWrite(c)
	_ = c.SetReadDeadline(time.Now().Add(refuseLinger))
	_, _ = io.Copy(io.Discard, c)
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

// idleReader moves the connection's read deadline before every read.
type idleReader struct {
	c    net.Conn
	idle time.Duration
}

func (r idleReader) Read(p []byte) (int, error) {
	_ = r.c.SetReadDeadline(time.Now().Add(r.idle))
	return r.c.Read(p)
}

func writeReply(c net.Conn, err error) {
	reply := uploadReply{OK: err == nil}
	if err != nil {
		reply.Error = err.Error()
	}
	_ = json.NewEncoder(c).Encode(reply)
}

func install(r *bufio.Reader, exe string) error {
	line, err := readLineLimited(r, maxHeaderBytes)
	if err != nil {
		return fmt.Errorf("read header: %w", err)
	}
	var h uploadHeader
	if err := json.Unmarshal(line, &h); err != nil {
		return fmt.Errorf("header: %w", err)
	}
	if h.Size <= 0 || h.Size > maxBinary {
		return fmt.Errorf("size %d out of range", h.Size)
	}
	want, err := hex.DecodeString(h.SHA256)
	if err != nil || len(want) != sha256.Size {
		return errors.New("bad sha256")
	}
	zr, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("gzip: %w", err)
	}
	defer zr.Close()
	f, err := newUploadStage(exe)
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := receiveBinary(zr, f, h.Size, want); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	// Preserve the executable kind before installing a verified replacement.
	if err := update.CheckReplace(exe, tmp); err != nil {
		return err
	}
	// It must run here (right OS and architecture, not truncated) before it replaces the working one.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, tmp, "version").CombinedOutput(); err != nil {
		return fmt.Errorf("the new binary does not run here: %v %s", err, strings.TrimSpace(string(out)))
	}
	// exe is the running node's own file: Windows refuses a rename over it, so it moves aside there first (#32712).
	return nodeupdate.ReplaceProgram(tmp, exe)
}

// The owner's PID is present from creation through validation and rename, even
// while the executable must be closed to run its version check.
func newUploadStage(exe string) (*os.File, error) {
	dir, prefix, ext := filepath.Dir(exe), filepath.Base(exe)+".upload-", filepath.Ext(exe)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok || !entry.Type().IsRegular() {
			continue
		}
		name, ok = strings.CutSuffix(name, ext)
		owner, nonce, split := strings.Cut(name, "-")
		pid, pErr := strconv.ParseInt(owner, 10, 32)
		n, nErr := strconv.ParseUint(nonce, 10, 32)
		if !ok || !split || pErr != nil || pid <= 0 || strconv.FormatInt(pid, 10) != owner ||
			nErr != nil || strconv.FormatUint(n, 10) != nonce || osproc.Alive(int(pid)) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return os.CreateTemp(dir, prefix+strconv.Itoa(os.Getpid())+"-*"+ext)
}

// receiveBinary consumes exactly one member without waiting for the peer to close.
func receiveBinary(zr *gzip.Reader, dst io.WriteCloser, size int64, want []byte) error {
	zr.Multistream(false) // stop at the end of the binary: the connection stays open for the answer
	sum := sha256.New()
	n, err := copyUpload(io.MultiWriter(dst, sum), io.LimitReader(zr, size+1))
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	switch {
	case err != nil:
		return fmt.Errorf("receive: %w", err)
	case n != size:
		return fmt.Errorf("got %d bytes, want %d", n, size)
	case !bytes.Equal(sum.Sum(nil), want):
		return errors.New("sha256 mismatch")
	}
	return nil
}

// Upload sends the binary at path over c (a connection to UploadPort) and waits for the node's answer.
func Upload(ctx context.Context, c net.Conn, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sum := sha256.New()
	size, err := copyUpload(sum, f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	deadlineSet := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = c.SetDeadline(time.Now())
		close(deadlineSet)
	})
	defer func() {
		if !stop() {
			<-deadlineSet
		}
	}()
	// Read concurrently so an early refusal wins over a broken pipe.
	answers := make(chan answer, 1)
	go func() {
		line, err := readLineLimited(bufio.NewReader(c), maxHeaderBytes)
		if err == nil || errors.Is(err, errLineTooLong) {
			_ = c.SetWriteDeadline(time.Now()) // stop sending on early refusal or malformed oversized reply
		}
		answers <- answer{line, err}
	}()
	sendErr := send(c, uploadHeader{Size: size, SHA256: hex.EncodeToString(sum.Sum(nil))}, f)
	var timeout <-chan time.Time
	if sendErr != nil {
		timer := time.NewTimer(answerWait)
		defer timer.Stop()
		timeout = timer.C
	}
	select {
	case a := <-answers:
		if a.err == nil {
			return parseReply(a.line)
		}
		if sendErr != nil && errors.Is(a.err, errLineTooLong) {
			return fmt.Errorf("no answer from the node: %w", a.err)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if sendErr != nil {
			return sendErr
		}
		return fmt.Errorf("no answer from the node: %w", a.err)
	case <-ctx.Done():
	case <-timeout:
	}
	// Join the reply reader before returning the connection to its owner.
	_ = c.SetReadDeadline(time.Now())
	<-answers
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return sendErr
}

// answerWait: how long a failed send still waits for the node's answer, which says why.
var answerWait = 5 * time.Second

type answer struct {
	line []byte
	err  error
}

var copyBuffers = sync.Pool{New: func() any { return new([32 << 10]byte) }}

func copyUpload(dst io.Writer, src io.Reader) (int64, error) {
	// File.WriteTo falls back to another allocating io.Copy for the hash and gzip writers.
	if f, ok := src.(*os.File); ok {
		src = struct{ io.Reader }{f}
	} else if wt, ok := src.(io.WriterTo); ok {
		return wt.WriteTo(dst)
	}
	buf := copyBuffers.Get().(*[32 << 10]byte)
	defer copyBuffers.Put(buf)
	return io.CopyBuffer(dst, src, buf[:])
}

type uploadWriter struct {
	wire *bufio.Writer
	zip  *gzip.Writer
}

var uploadWriters = sync.Pool{New: func() any {
	wire := bufio.NewWriter(io.Discard)
	zip, _ := gzip.NewWriterLevel(wire, gzip.BestSpeed)
	return &uploadWriter{wire, zip}
}}

// send writes the header line and one complete gzip member.
func send(c net.Conn, h uploadHeader, f io.Reader) error {
	w := uploadWriters.Get().(*uploadWriter)
	w.wire.Reset(c)
	w.zip.Reset(w.wire)
	defer func() {
		w.wire.Reset(nil) // Detach the connection, including on a partial write.
		uploadWriters.Put(w)
	}()
	if err := json.NewEncoder(w.wire).Encode(h); err != nil {
		return err
	}
	_, err := copyUpload(w.zip, f)
	if err == nil {
		err = w.zip.Close()
	}
	if err == nil {
		err = w.wire.Flush()
	}
	if err != nil {
		return fmt.Errorf("send: %w", err)
	}
	return nil
}

func parseReply(line []byte) error {
	var reply uploadReply
	if err := json.Unmarshal(line, &reply); err != nil {
		return fmt.Errorf("answer: %w", err)
	}
	if !reply.OK {
		return errors.New(reply.Error)
	}
	return nil
}

// Executable is the file a running personad was started from, symlinks resolved: what an upload replaces.
func Executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}
