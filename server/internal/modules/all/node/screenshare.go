//go:build !persona_without_screen_share && !persona_core_only

package node

import (
	"io"
	"net"

	"github.com/nwverse/persona/server/internal/modules/screen-share/nodescreen"
	"github.com/nwverse/persona/server/internal/modules/screen-share/screenlink"
	"github.com/nwverse/persona/server/internal/node/screenport"
)

// The screen-share module on the node: a live screen's session (#6398) over the hub's relays and, where the macOS
// firewall would not ask, this computer's direct routes, plus the hardware video / Phone Screen cluster and the RFB
// pixel-scroll parser (internal/modules/screen-share/nodescreen).
func init() {
	screenport.Provide("screen-share", func(logf func(string, ...any)) screenport.Links {
		r := screenlink.NewRegistry(screenlink.DefaultLimits, logf)
		if d, err := screenlink.NewDirect(logf); err != nil {
			logf("screen: no direct routes: %v", err)
		} else {
			r.EnableDirect(d)
		}
		return screenLinks{r}
	})
	// Per-node media service: the node core builds it with its host (mux, awake, sessions, logger).
	screenport.ProvideMedia("screen-share", func(host screenport.Host) screenport.Media {
		return nodescreen.New(host)
	})
	// Machine-wide video/phone statuses.
	screenport.ProvideStatus("screen-share", nodescreen.Status())
	// RFB pixel-scroll record parser used by the core's Persona Input session.
	screenport.ProvideInputWrap("screen-share", func(c net.Conn, sink screenport.InputSink) net.Conn {
		return nodescreen.WrapInput(c, sink)
	})
}

// screenLinks is the module's registry as the node's port has it.
type screenLinks struct{ r *screenlink.Registry }

func (l screenLinks) Get(pair string) screenport.Session {
	if s := l.r.Get(pair); s != nil {
		return s
	}
	return nil // not a typed nil: the node checks for none
}

func (l screenLinks) Open(pair string, rfb io.ReadWriteCloser) io.ReadWriteCloser {
	_, relay := l.r.Open(pair, rfb)
	return relay
}

func (l screenLinks) EndAll() { l.r.EndAll() }

func (l screenLinks) Len() int { return l.r.Len() }
