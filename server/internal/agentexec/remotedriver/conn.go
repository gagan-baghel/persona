package remotedriver

import "context"

// Conn is the transport port the Driver uses. It is the JSON-RPC client the
// node side adapts *runtimeConn onto; the driver package itself never imports
// the node package.
//
// Implementations must be safe for concurrent use (the registry may issue
// overlapping calls) and Call must return promptly when ctx is cancelled or
// the connection is gone.
type Conn interface {
	// Call performs one JSON-RPC request. params and out are typed structs;
	// this port deliberately has no map[string]any overload.
	Call(ctx context.Context, method string, params, out any) error
	// Done closes when the connection is no longer usable, so a Driver call
	// can fail fast with runtime_away instead of hanging on a dead peer.
	Done() <-chan struct{}
	// Info returns the hello metadata the connection advertised.
	Info() Info
}

// Info is the read-only identity/metadata of one remote runtime connection.
// Construct it with NewInfo; fields are private so callers cannot assemble a
// mismatched identity.
type Info struct {
	runtimeID string
	family    string
	agent     string
}

// NewInfo builds connection metadata.
func NewInfo(runtimeID, family, agent string) Info {
	return Info{runtimeID: runtimeID, family: family, agent: agent}
}

// RuntimeID is the hello runtime id (also the default family/space kind).
func (i Info) RuntimeID() string { return i.runtimeID }

// Family is the canonical family when the ticket/descriptor authorized one;
// empty for an ext-namespaced fallback identity.
func (i Info) Family() string { return i.family }

// Agent is the agent its sessions run, when it differs from the runtime.
func (i Info) Agent() string { return i.agent }

// Capabilities is the closed set of agentexec capability tables this
// connection advertised in hello (caps) or the driver_spi feature block. A
// false bit means the matching Driver method fails with CodeUnsupported and
// the W7-2c registry does not register that table. Build with the With*
// setters; the zero value advertises nothing.
type Capabilities struct {
	start       bool
	send        bool
	interrupt   bool
	stop        bool
	discover    bool
	modelInvoke bool
	usage       bool
	checkpoint  bool
	restore     bool
}

// WithStart toggles the Starter capability.
func (c Capabilities) WithStart(v bool) Capabilities { c.start = v; return c }

// WithSend toggles the Sender capability.
func (c Capabilities) WithSend(v bool) Capabilities { c.send = v; return c }

// WithInterrupt toggles the Interrupter capability.
func (c Capabilities) WithInterrupt(v bool) Capabilities { c.interrupt = v; return c }

// WithStop toggles the Stopper capability.
func (c Capabilities) WithStop(v bool) Capabilities { c.stop = v; return c }

// WithDiscover toggles the Discoverer capability.
func (c Capabilities) WithDiscover(v bool) Capabilities { c.discover = v; return c }

// WithModelInvoke toggles the ModelInvoker capability.
func (c Capabilities) WithModelInvoke(v bool) Capabilities { c.modelInvoke = v; return c }

// WithUsage toggles the UsageReader capability.
func (c Capabilities) WithUsage(v bool) Capabilities { c.usage = v; return c }

// WithCheckpoint toggles the Checkpointer capability.
func (c Capabilities) WithCheckpoint(v bool) Capabilities { c.checkpoint = v; return c }

// WithRestore toggles the Restorer capability.
func (c Capabilities) WithRestore(v bool) Capabilities { c.restore = v; return c }

// Has reports whether the named capability bit is set. Capability names are
// the stable Cap* string constants.
func (c Capabilities) Has(cap string) bool {
	switch cap {
	case CapStart:
		return c.start
	case CapSend:
		return c.send
	case CapInterrupt:
		return c.interrupt
	case CapStop:
		return c.stop
	case CapDiscover:
		return c.discover
	case CapModelInvoke:
		return c.modelInvoke
	case CapUsage:
		return c.usage
	case CapCheckpoint:
		return c.checkpoint
	case CapRestore:
		return c.restore
	default:
		return false
	}
}

// Capability names gate one agentexec surface. They are plain string constants
// rather than a named primitive type so the package introduces no app-named
// primitive count.
const (
	CapStart       = "start"
	CapSend        = "send"
	CapInterrupt   = "interrupt"
	CapStop        = "stop"
	CapDiscover    = "discover"
	CapModelInvoke = "model_invoke"
	CapUsage       = "usage"
	CapCheckpoint  = "checkpoint"
	CapRestore     = "restore"
)
