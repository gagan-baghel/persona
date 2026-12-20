package computerport

// The Cua program (Computer Use Agent / LCU) is the second built-in program of the computer-use module after ego.
// Its implementation lives in internal/modules/computer-use/nodecua; the node root routes the reserved "cua"
// built-in slot (internal/node/builtin.go) through CuaBridge. A build without the module (persona_without_computer_use,
// persona_core_only) or one the switch set off provides none, so the node lists no cua program in node.info and the
// hub hides the CUA surfaces. Every signature uses the strong proto/wire types; no ComputerResult or wire struct is
// degraded to map[string]any (the small nolock/cursor acknowledgements were always plain JSON objects).

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/moduleswitch"

	"github.com/nwverse/persona/server/internal/proto"
)

// ErrNoBuiltinMethod is the shared "this built-in program has no such method" sentinel. The node root maps it to the
// extension CodeUnknownMethod RPC error; the module's adapter translates its own internal sentinel to this value so
// identity survives the port boundary.
var ErrNoBuiltinMethod = errors.New("no such method")

// CuaElicit surfaces one LCU confirmation card on the hub/phone and returns the model's answer. A nil callback or an
// error cancels the call; the module never accepts by default. It is the node's peer-bound callback injected per call.
type CuaElicit func(ctx context.Context, conversation string, params json.RawMessage) (map[string]any, error)

// CuaHost is the node-core capability the CUA/LCU implementation needs but does not own: the machine-wide screen and
// phone probes, the awake/no-lock holds and the macOS clipboard/lock operations. The node root registers its
// implementation at startup (ProvideCuaHost); unlike the bridge this is always-on core state, so it is a plain
// injectable host rather than a switchable module port.
type CuaHostBridge interface {
	ScreenVideo(ctx context.Context) *proto.ScreenVideo
	ScreenInput(ctx context.Context) *proto.ScreenInput
	PhoneScreen(ctx context.Context) *proto.PhoneScreen
	// ScreenSharing reports whether macOS Screen Sharing (RFB) answers on localhost:5900.
	ScreenSharing(ctx context.Context) bool
	AwakeOperated()
	Clipboard(ctx context.Context, params json.RawMessage) (any, error)
	LockScreen(ctx context.Context) error
	// SetNoLock turns the "do not auto-lock" hold on or off and reports whether the hold is currently active.
	SetNoLock(on bool) bool
}

var cuaHost CuaHostBridge

// ProvideCuaHost registers the node core's CuaHost. Called once by the node root's wiring.
func ProvideCuaHost(h CuaHostBridge) { cuaHost = h }

// CuaHost returns the registered node-core host, nil in a build or test that did not wire one.
func CuaHost() CuaHostBridge { return cuaHost }

// CuaBridge is the cua built-in program's methods, as the node routes them (internal/node/builtin.go): status, call,
// inspect, install/grant, cancel, clipboard, cursor, nolock and lock, plus the LCU backend entry.
type CuaBridge interface {
	// Status is computer.status for the chosen backend (cua/lcu/auto).
	Status(ctx context.Context, params json.RawMessage) proto.Computer
	// Call runs one computer.call, routing cua vs LCU by params.backend. lcu is the node's per-connection LCU caller
	// (already bound to the current hub peer); the LCU branch invokes it.
	Call(ctx context.Context, params json.RawMessage, lcu func(context.Context, json.RawMessage) (*proto.ComputerResult, error)) (*proto.ComputerResult, error)
	// Inspect runs computer.inspect (Cua Driver only; LCU has no inspect method).
	Inspect(ctx context.Context, params json.RawMessage) (*proto.ComputerResult, error)
	// Install starts an install (method "install") or permission grant (method "grant"), returning the new status.
	Install(ctx context.Context, params json.RawMessage, method string) (proto.Computer, error)
	// Cancel stops the running install/grant job and returns the status.
	Cancel(ctx context.Context, params json.RawMessage) proto.Computer
	// Clipboard reads or sets the live screen's clipboard.
	Clipboard(ctx context.Context, params json.RawMessage) (any, error)
	// Cursor toggles the agent cursor overlay.
	Cursor(ctx context.Context, params json.RawMessage) (any, error)
	// NoLock sets the "don't auto-lock while on" hold and reports its state.
	NoLock(ctx context.Context, params json.RawMessage) (any, error)
	// Lock locks the screen and returns the status.
	Lock(ctx context.Context, params json.RawMessage) (proto.Computer, error)
	// LCUCall runs one computer.call on the LCU backend directly, using elicit for its confirmation cards. It backs
	// the node's N-1/per-connection lcu caller.
	LCUCall(ctx context.Context, params json.RawMessage, elicit CuaElicit) (*proto.ComputerResult, error)
}

// The port name ends with the package name so the composition-root switch checker can match ProvideCua's call.
var cuaPort = moduleswitch.NewPort[CuaBridge]("node/computerport/cua")

// ProvideCua sets the computer-use module's cua bridge under its module id; the composition root calls it from init.
func ProvideCua(module string, b CuaBridge) { cuaPort.Provide(module, b) }

// Cua is the module's cua bridge, nil when this build has no computer-use module or the switch set it off.
func Cua(s moduleswitch.Set) CuaBridge {
	b, _ := cuaPort.Get(s)
	return b
}

// CuaGate is the agent-session safety gate for direct Cua Driver calls (MCP tools and `cua-driver call` in Bash).
// The node's hook generation calls it through the port so the gate stays in the optional module.
type CuaGateBridge interface {
	// ToolOf returns the Cua Driver tool behind an MCP tool name, "" for another server.
	ToolOf(name string) string
	// Verdict returns why a direct Cua Driver tool call is refused, "" to allow it.
	Verdict(ctx context.Context, tool string, args json.RawMessage) string
	// BashVerdict returns why a Bash command containing cua-driver calls is refused, "" to allow it.
	BashVerdict(ctx context.Context, cmd string) string
}

var cuaGatePort = moduleswitch.NewPort[CuaGateBridge]("node/computerport/cuagate")

// ProvideCuaGate registers the computer-use module's Cua safety gate.
func ProvideCuaGate(module string, g CuaGateBridge) { cuaGatePort.Provide(module, g) }

// CuaGate returns the module's gate, nil when the module is absent or switched off; callers treat nil as "no cua
// specific restriction".
func CuaGate(s moduleswitch.Set) CuaGateBridge {
	g, _ := cuaGatePort.Get(s)
	return g
}
