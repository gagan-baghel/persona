package publicshare

// roleFullShare is the full-device role literal shared with the root auth model.
// It is the same wire value as the root roleFull constant ("full").
const roleFullShare = "full"

// Sharing is the stateful single writer for the conversation/agent share and
// sharing-site takeover surface (SHARE-1, #34788). It owns the in-memory
// sharing-site pointer (sharingSiteState in sharing_site.go) and the anonymous
// ingress buckets (shareIngress in sharing_http.go). All durable state and every
// root process capability are reached through Host. The root *Hub keeps a lazy
// Sharing and exposes thin same-name forwarders so the package-hub white-box
// suite and the rest of the root compile and behave unchanged.
type Sharing struct {
	host Host

	// shareSite mirrors the former Hub.shareSite field.
	shareSite sharingSiteState
}

// NewSharing builds the takeover service over a root Host.
func NewSharing(host Host) *Sharing {
	return &Sharing{host: host}
}

// SetHost installs the host after construction. The root constructs the service
// lazily once Hub is fully initialized; tests may also install a fake host.
func (s *Sharing) SetHost(host Host) { s.host = host }

// Host exposes the injected port for adapters and tests.
func (s *Sharing) Host() Host { return s.host }
