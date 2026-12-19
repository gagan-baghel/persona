//go:build unix

package hubedge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

func TestSlotSwitchFailsWhenEdgePipeBreaksOrClosesWithoutRelease(t *testing.T) {
	t.Run("write_error", func(t *testing.T) {
		writeErr := errors.New("broken pipe")
		s := &Slot{
			Name:     "a",
			out:      &lineWriter{w: errWriter{err: writeErr}},
			activate: make(chan struct{}),
			released: make(chan struct{}),
		}
		err := s.Switch(context.Background(), "/bin/true", "", KindUpdate, 2)
		if err == nil {
			t.Fatal("Switch returned nil when writing MsgSwitch failed")
		}
		if !errors.Is(err, writeErr) {
			t.Fatalf("Switch error = %v, want %v", err, writeErr)
		}
		select {
		case <-s.Released():
		default:
			t.Fatal("slot was not marked released after edge write failure")
		}
	})

	for _, tc := range []struct {
		name    string
		release bool
	}{{"eof_without_release", false}, {"explicit_release_succeeds", true}} {
		t.Run(tc.name, func(t *testing.T) {
			in, edgeOut, err := os.Pipe()
			requireNoError(t, err)
			edgeIn, out, err := os.Pipe()
			requireNoError(t, err)
			defer edgeIn.Close()
			defer edgeOut.Close()
			s := &Slot{Name: "a", activate: make(chan struct{}), released: make(chan struct{})}
			s.connect(in, out)
			done := make(chan error, 1)
			go func() { done <- s.Switch(t.Context(), "/bin/true", "", KindUpdate, 2) }()
			var sent Msg
			requireNoError(t, json.NewDecoder(edgeIn).Decode(&sent))
			if sent.T != MsgSwitch || sent.Expect != 2 {
				t.Fatalf("switch frame = %+v", sent)
			}
			if tc.release {
				requireNoError(t, json.NewEncoder(edgeOut).Encode(Msg{T: MsgRelease}))
			}
			edgeOut.Close()
			if err := receiveWithin(t, done, 5*time.Second, "Switch did not return"); (err == nil) != tc.release {
				t.Fatalf("release %t, Switch returned %v", tc.release, err)
			}
		})
	}
}

func TestUnconfirmedPropagatesUpdateRecoveryFailure(t *testing.T) {
	te, o := edgeFixture(t, "v1")
	badActivate := te.binary("bad-activate")
	old := &proc{name: "a", binary: o.Binary, exited: make(chan struct{})}
	close(old.exited)

	admitErr := errors.New("recovery journal mismatch")
	gate := make(chan struct{})
	close(gate)
	o.RestoreUpdate = func(build int64, cause error) (string, bool, error) {
		if build != 2 || cause != nil {
			t.Errorf("RestoreUpdate(%d, %v), want (2, nil)", build, cause)
		}
		return badActivate, true, nil
	}
	o.AdmitStart = func(string) (bool, error) { return false, admitErr }
	e := &edge{ctx: t.Context(), active: old, gate: gate, served: "a", confirmBuild: 2, restoreBuild: 2, confirmBy: time.NewTimer(time.Hour), o: o}
	requireNoError(t, os.MkdirAll(o.RunDir, 0o700))
	err := e.unconfirmed()
	if !errors.Is(err, errUpdateRecovery) || !errors.Is(err, admitErr) {
		t.Fatalf("unconfirmed() = %v, want errUpdateRecovery wrapping %v", err, admitErr)
	}
}

func TestFromActiveRejectsInvalidPrevBinary(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "ok-bin")
	requireNoError(t, os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o700))
	var out bytes.Buffer
	p := &proc{name: "a", binary: bin, out: &lineWriter{w: &out}, exited: make(chan struct{})}
	gate := make(chan struct{})
	close(gate)
	e := &edge{
		ctx:    context.Background(),
		active: p,
		gate:   gate,
		o:      Options{Logf: func(string, ...any) {}},
	}

	if err := e.fromActive(p, Msg{T: MsgSwitch, Binary: bin, Prev: "relative/prev", Kind: KindDeploy}); err != nil {
		t.Fatalf("fromActive returned %v, want nil (with MsgSwitchFailed sent)", err)
	}
	var reply Msg
	if err := json.Unmarshal(bytes.TrimSpace(out.Bytes()), &reply); err != nil {
		t.Fatalf("expected MsgSwitchFailed reply, got %q (%v)", out.String(), err)
	}
	if reply.T != MsgSwitchFailed || !strings.Contains(reply.Reason, "not an absolute path") {
		t.Fatalf("reply = %+v, want MsgSwitchFailed for relative Prev path", reply)
	}
}
