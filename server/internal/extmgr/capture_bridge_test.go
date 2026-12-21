package extmgr

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/recordinghost"
)

func TestCaptureBridgeSeamConfigFailClosed(t *testing.T) {
	if _, err := NewCaptureBridge("", "token"); !errors.Is(err, ErrCaptureBridgeConfig) {
		t.Fatalf("empty socket error = %v", err)
	}
	if _, err := NewCaptureBridge("capture.sock", ""); !errors.Is(err, ErrCaptureBridgeConfig) {
		t.Fatalf("empty token error = %v", err)
	}

	capture, err := NewCaptureBridge("unused.sock", "token")
	if err != nil {
		t.Fatal(err)
	}
	var _ recordinghost.Capture = capture
	if err := capture.(interface{ Close() error }).Close(); err != nil {
		t.Fatal(err)
	}
}
