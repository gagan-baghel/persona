//go:build unix

package managerupdate

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestRunPostLockReReadsTerminallyStoppedReceipt(t *testing.T) {
	c, p := fixture(t)
	prepare(t, p)

	receiptPath := filepath.Join(txDir(p), "receipt.json")
	if err := os.Remove(receiptPath); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(receiptPath, 0600); err != nil {
		t.Fatal(err)
	}
	stoppedPath := filepath.Join(txDir(p), "receipt.stopped.json")
	if err := writeJSON(stoppedPath, receipt(p, "checked", errors.New("previous check failed"))); err != nil {
		t.Fatal(err)
	}

	writerErr := make(chan error, 1)
	go func() {
		w, err := os.OpenFile(receiptPath, os.O_WRONLY, 0)
		if err != nil {
			writerErr <- err
			return
		}
		// Run() has opened the FIFO for its pre-lock readReceipt and is blocked
		// reading from it. Atomically replace receipt.json with the stopped
		// receipt before unblocking read #1 so the post-lock read observes the
		// terminally stopped state.
		if err := os.Rename(stoppedPath, receiptPath); err != nil {
			_ = w.Close()
			writerErr <- err
			return
		}
		b, err := json.Marshal(receipt(p, "checked", nil))
		if err == nil {
			_, err = w.Write(b)
		}
		writerErr <- errors.Join(err, w.Close())
	}()

	commandsCalled := 0
	c.Command = func(ctx context.Context, n string, a ...string) ([]byte, error) {
		commandsCalled++
		return nil, errors.New("command must not run for a terminally stopped transaction")
	}

	r, err := c.Run(context.Background(), p)
	if wErr := <-writerErr; wErr != nil {
		t.Fatalf("fifo writer failed: %v", wErr)
	}
	if err != nil {
		t.Fatalf("unexpected Run error: %v", err)
	}
	if commandsCalled != 0 {
		t.Fatalf("expected 0 commands for terminally stopped receipt, got %d", commandsCalled)
	}
	if r.Phase != "checked" || r.Error != "previous check failed" {
		t.Fatalf("expected terminally stopped receipt to be returned unchanged, got %+v", r)
	}
}
