package nodecua

// Host is the node-core environment the CUA/LCU cluster needs. It is implemented by the node root (which owns the
// machine probes, the awake/no-lock holds and the macOS clipboard/lock helpers) and injected by the composition root
// through computerport.CuaHost. The default host is a safe no-op so the package's white-box tests and non-macOS builds
// run without the node root; production wiring replaces it.

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/proto"
)

// errHostUnavailable is the default host's answer for a core-owned action; production wires the real host.
var errHostUnavailable = errors.New("this operation needs the node core host")

// Host is the core-provided side of the CUA cluster.
type Host interface {
	ScreenVideo(ctx context.Context) *proto.ScreenVideo
	ScreenInput(ctx context.Context) *proto.ScreenInput
	PhoneScreen(ctx context.Context) *proto.PhoneScreen
	ScreenSharing(ctx context.Context) bool
	AwakeOperated()
	Clipboard(ctx context.Context, params json.RawMessage) (any, error)
	LockScreen(ctx context.Context) error
	SetNoLock(on bool) bool
}

// defaultHost keeps status probes empty and makes mutating host actions no-ops; it is the test/trimmed-build value.
type defaultHost struct{}

func (defaultHost) ScreenVideo(context.Context) *proto.ScreenVideo { return nil }
func (defaultHost) ScreenInput(context.Context) *proto.ScreenInput { return nil }
func (defaultHost) PhoneScreen(context.Context) *proto.PhoneScreen { return nil }
func (defaultHost) ScreenSharing(context.Context) bool             { return false }
func (defaultHost) AwakeOperated()                                 {}
func (defaultHost) Clipboard(context.Context, json.RawMessage) (any, error) {
	return nil, errHostUnavailable
}
func (defaultHost) LockScreen(context.Context) error { return errHostUnavailable }
func (defaultHost) SetNoLock(bool) bool              { return false }

var host Host = defaultHost{}

// SetHost installs the node-core host. Called once by the composition adapter; nil is ignored so a wiring order gap
// never replaces the safe default.
func SetHost(h Host) {
	if h != nil {
		host = h
	}
}

// FillTaker consumes a secret-fill ticket staged by the node core's secret stage and returns its values, removing the
// ticket; nil when unknown/used/expired. The composition root hands it computerport.TakeFill, mirroring nodebrowser.
type FillTaker func(ticket string) [][]byte

var fillTaker FillTaker

// SetFillTaker installs the core secret-stage ticket reader.
func SetFillTaker(t FillTaker) { fillTaker = t }

// takeFill reads a staged ticket through the injected taker; nil when none is wired or the ticket is gone.
func takeFill(ticket string) [][]byte {
	if fillTaker == nil {
		return nil
	}
	return fillTaker(ticket)
}
