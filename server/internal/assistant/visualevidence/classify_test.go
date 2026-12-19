package visualevidence

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestClassifyUnresolvedWritesOnlyDeterministicCodes(t *testing.T) {
	type shot struct{ imgKey, path, errCode string }
	shots := []shot{
		{"", "/ok.png", ""},
		{"", "/outside.png", ""},
		{"img_v3_ready", "/ok2.png", ""},
		{"", "/ok3.png", "timeout"},
		{"", "", ""},
	}
	var readPaths []string
	read := func(_ context.Context, i int) (string, error) {
		readPaths = append(readPaths, shots[i].path)
		if shots[i].path == "/outside.png" {
			return "invalid_path", errors.New("outside roots")
		}
		return "", nil
	}
	var written []string
	write := func(i int, code string) {
		shots[i].errCode = code
		written = append(written, code)
	}
	changed := ClassifyUnresolved(context.Background(), len(shots),
		func(i int) (string, string, string) {
			return shots[i].imgKey, shots[i].path, shots[i].errCode
		}, read, write, time.Second, 2*time.Second)
	if !changed {
		t.Fatal("ClassifyUnresolved reported no change after marking the outside shot")
	}
	if shots[0].errCode != "" {
		t.Errorf("readable shot must stay unclassified: %+v", shots[0])
	}
	if shots[1].errCode != "invalid_path" {
		t.Errorf("outside shot code = %q, want invalid_path", shots[1].errCode)
	}
	if shots[2].errCode != "" || shots[3].errCode != "timeout" || shots[4].errCode != "" {
		t.Errorf("resolved/already-outcome/empty shots must be untouched: %+v", shots)
	}
	wantPaths := []string{"/ok.png", "/outside.png"}
	if len(readPaths) != len(wantPaths) {
		t.Fatalf("read paths = %v, want %v (resolved/errored/keyless shots skipped)", readPaths, wantPaths)
	}
	for i := range wantPaths {
		if readPaths[i] != wantPaths[i] {
			t.Fatalf("read paths = %v, want %v", readPaths, wantPaths)
		}
	}
	if len(written) != 1 || written[0] != "invalid_path" {
		t.Fatalf("written codes = %v, want [invalid_path]", written)
	}
}

func TestClassifyUnresolvedTransientCodeIsStoredButNotPermanent(t *testing.T) {
	errCode := ""
	read := func(_ context.Context, _ int) (string, error) {
		return "timeout", context.DeadlineExceeded
	}
	write := func(_ int, code string) { errCode = code }
	changed := ClassifyUnresolved(context.Background(), 1,
		func(int) (string, string, string) { return "", "/slow.png", "" },
		read, write, time.Second, time.Second)
	if !changed {
		t.Fatal("transient code is written for retry, so the pass reports a change")
	}
	if errCode != "timeout" {
		t.Fatalf("transient code is still stored for retry, got %q", errCode)
	}
	if RejectCode("", errCode) != "" {
		t.Fatal("timeout must not be a deterministic rejection")
	}
}
