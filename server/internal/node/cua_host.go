package node

// Core-owned machine services the computer-use module's CUA/LCU cluster needs (internal/modules/computer-use/nodecua).
// The module never imports this package; the composition root injects cuaHost through computerport. CuaHost at
// call time, lazily, so init ordering between the node root and the module composition root cannot leave the safe
// default in place.

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"

	"github.com/nwverse/persona/server/internal/node/computerport"
	"github.com/nwverse/persona/server/internal/proto"
)

// installOS is the OS the node installs on (tests say darwin). installArch is its architecture (tests say arm64).
// The CUA installer that moved into nodecua keeps its own copy; these remain for the node root's awake/clipboard
// platform gates.
var (
	installOS   = runtime.GOOS
	installArch = runtime.GOARCH
)

// errCuaUnavailable is returned for a cua call when the computer-use module supplied no bridge: a build with
// persona_without_computer_use/persona_core_only, or one the hub switched off. builtinProgramsInfo already hides cua
// in that case, so this is the defensive answer for a direct or N-1-named call.
var errCuaUnavailable = errors.New("cua computer control is unavailable on this node: the computer-use module is not built in or is switched off")

// cuaHost adapts the node root's machine-wide probes and holds to computerport.CuaHostBridge.
type cuaHost struct{}

func (cuaHost) ScreenVideo(ctx context.Context) *proto.ScreenVideo { return screenVideoStatus(ctx) }
func (cuaHost) ScreenInput(ctx context.Context) *proto.ScreenInput { return screenInputStatus(ctx) }
func (cuaHost) PhoneScreen(ctx context.Context) *proto.PhoneScreen { return phoneScreenStatus(ctx) }
func (cuaHost) ScreenSharing(ctx context.Context) bool             { return screenSharing(ctx) }
func (cuaHost) AwakeOperated()                                     { awake.operated() }
func (cuaHost) Clipboard(ctx context.Context, params json.RawMessage) (any, error) {
	return macClipboard(ctx, params)
}
func (cuaHost) LockScreen(ctx context.Context) error { return lockScreen(ctx) }
func (cuaHost) SetNoLock(on bool) bool {
	noLock.set(on)
	return noLock.held()
}

func init() { computerport.ProvideCuaHost(cuaHost{}) }

// cuaBridgeFor returns the active computer-use module's CUA bridge. It is a package variable so tests can replace it,
// mirroring browserBridgeFor.
var cuaBridgeFor = computerport.Cua

// cuaGateFor returns the active computer-use module's CUA safety gate. Tests replace it with a stub; nil means no
// cua-specific restriction.
var cuaGateFor = computerport.CuaGate

// cuaToolOf is the hook gate's tool-name translation through the port; an absent module maps every name to "".
func cuaToolOf(name string) string {
	g := cuaGateFor(nodeModules())
	if g == nil {
		return ""
	}
	return g.ToolOf(name)
}

func cuaVerdict(ctx context.Context, tool string, args json.RawMessage) string {
	g := cuaGateFor(nodeModules())
	if g == nil {
		return ""
	}
	return g.Verdict(ctx, tool, args)
}

func cuaBashVerdict(ctx context.Context, command string) string {
	g := cuaGateFor(nodeModules())
	if g == nil {
		return ""
	}
	return g.BashVerdict(ctx, command)
}
