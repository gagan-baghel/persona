//go:build !persona_without_computer_use && !persona_core_only

package node

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/nwverse/persona/server/internal/modules/computer-use/nodecua"
	"github.com/nwverse/persona/server/internal/node/computerport"
	"github.com/nwverse/persona/server/internal/proto"
)

// The CUA/LCU built-in program of the computer-use module, adapted to the node core's computerport.CuaBridge and
// CuaGateBridge. The implementation lives in internal/modules/computer-use/nodecua; this file is the thin composition
// seam, mirroring computerUseBrowserBridge for ego. A build with persona_without_computer_use or persona_core_only
// compiles this file out, so computerport.Cua/CuaGate are nil and the node lists no cua program.
func init() {
	computerport.ProvideCua("computer-use", cuaBridge{})
	computerport.ProvideCuaGate("computer-use", cuaGate{})
}

// cuaWiringOnce installs the node core host and the secret-fill taker into nodecua before its first call. The host
// is registered by the node root's init (internal/node/cua_host.go); the node binary links both packages, but the
// composition package does not import the root, so read the port lazily after every init has run. This mirrors the
// browser bridge's fillTakerOnce.
var cuaWiringOnce sync.Once

func wireCua() {
	cuaWiringOnce.Do(func() {
		nodecua.SetHost(computerport.CuaHost())
		nodecua.SetFillTaker(computerport.TakeFill)
	})
}

type cuaBridge struct{}

func (cuaBridge) Status(ctx context.Context, params json.RawMessage) proto.Computer {
	wireCua()
	return nodecua.Status(ctx, params)
}

func (cuaBridge) Call(ctx context.Context, params json.RawMessage, lcu func(context.Context, json.RawMessage) (*proto.ComputerResult, error)) (*proto.ComputerResult, error) {
	wireCua()
	return nodecua.Call(ctx, params, lcu)
}

func (cuaBridge) Inspect(ctx context.Context, params json.RawMessage) (*proto.ComputerResult, error) {
	wireCua()
	res, err := nodecua.Inspect(ctx, params)
	if errors.Is(err, nodecua.ErrNoMethod) {
		// Translate to the core sentinel so builtinCall's errors.Is maps it to CodeUnknownMethod.
		return nil, computerport.ErrNoBuiltinMethod
	}
	return res, err
}

func (cuaBridge) Install(ctx context.Context, params json.RawMessage, method string) (proto.Computer, error) {
	wireCua()
	return nodecua.Install(ctx, params, method)
}

func (cuaBridge) Cancel(ctx context.Context, params json.RawMessage) proto.Computer {
	wireCua()
	return nodecua.Cancel(ctx, params)
}

func (cuaBridge) Clipboard(ctx context.Context, params json.RawMessage) (any, error) {
	wireCua()
	return nodecua.Clipboard(ctx, params)
}

func (cuaBridge) Cursor(ctx context.Context, params json.RawMessage) (any, error) {
	wireCua()
	return nodecua.Cursor(ctx, params)
}

func (cuaBridge) NoLock(ctx context.Context, params json.RawMessage) (any, error) {
	wireCua()
	return nodecua.NoLock(ctx, params)
}

func (cuaBridge) Lock(ctx context.Context, params json.RawMessage) (proto.Computer, error) {
	wireCua()
	return nodecua.Lock(ctx, params)
}

func (cuaBridge) LCUCall(ctx context.Context, params json.RawMessage, elicit computerport.CuaElicit) (*proto.ComputerResult, error) {
	wireCua()
	return nodecua.LCUCall(ctx, params, elicit)
}

type cuaGate struct{}

func (cuaGate) ToolOf(name string) string { return nodecua.GateToolOf(name) }

func (cuaGate) Verdict(ctx context.Context, tool string, args json.RawMessage) string {
	return nodecua.GateVerdict(ctx, tool, args)
}

func (cuaGate) BashVerdict(ctx context.Context, command string) string {
	return nodecua.GateBashVerdict(ctx, command)
}
