package runnerproto

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Launch resources cross only the private bootstrap socket and are never persisted.
type Resources struct {
	CachePolicy   *assistantwire.CacheKeepalive
	CacheUpstream string
	ProxyEnv      map[string]string
	GateSocket    string
}
type Endpoints struct{ CacheBase, GateBase string }
type Child struct {
	Argv, Env   []string
	Cwd         string
	CommandLine string
	// Runtime names what the child is (claude, codex, ...); the host records it in its metadata.
	Runtime string `json:",omitempty"`
}
type CacheControl struct {
	Action  string
	Message string
	Now     time.Time
	Policy  *assistantwire.CacheKeepalive
	Idle    bool
}
