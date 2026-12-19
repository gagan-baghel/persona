// Package negotiation resolves the optional host capabilities an extension advertises at initialize.
// The declaration is additive wire data; resolution is local, deterministic and fails closed.
//
//persona:layer contract
package negotiation

// Well-known capabilities. An extension may advertise names a host does not know; the host answers unsupported
// instead of inferring support from the extension's package version.
const (
	UIActionDeadline = "ui.action.deadline"
	UIActionMethod   = "ui.action"
)

// Status is the outcome of one capability query.
type Status string

const (
	// Supported means both peers name the capability, contribution and method. Version and DeadlineMS are bounded by
	// the host's offer.
	Supported Status = "supported"
	// Unsupported covers an unknown capability, a missing or ambiguous method, and an invalid declaration. It never
	// means that the host guessed from a package version.
	Unsupported Status = "unsupported"
)

// Set is the extension's host_capabilities declaration. A nil Set is an old extension with no declaration. A non-nil
// empty Set is an explicit declaration with no supported capabilities; callers can therefore keep legacy fallbacks
// only for old peers.
type Set []Capability

// Capability advertises one host feature. Methods are separate so two contributions of one extension can negotiate
// different versions of the same method.
type Capability struct {
	Name    string   `json:"name"`
	Methods []Method `json:"methods,omitempty"`
}

// Method advertises the greatest protocol version the extension supports for one contribution's method. DeadlineMS
// is the extension's own requested bound in milliseconds; zero leaves the caller's ordinary bound unchanged. A host
// always clamps a positive request to its own maximum.
type Method struct {
	Contribution string `json:"contribution"`
	Name         string `json:"name"`
	Version      int    `json:"version"`
	DeadlineMS   int64  `json:"deadline_ms,omitempty"`
}

// Request is the host's offer. MaxVersion is required. MaxDeadlineMS of zero performs version negotiation without a
// deadline limit.
type Request struct {
	Capability    string
	Contribution  string
	Method        string
	MaxVersion    int
	MaxDeadlineMS int64
}

// Result is the bounded answer to a Request. Version and DeadlineMS are zero when Status is Unsupported.
type Result struct {
	Status     Status `json:"status"`
	Version    int    `json:"version,omitempty"`
	DeadlineMS int64  `json:"deadline_ms,omitempty"`
}

// Negotiate resolves one capability without consulting package versions. Only exact capability, contribution and
// method names match. Duplicate matching declarations and invalid selected values are unsupported rather than
// ambiguously trusted. Unknown capabilities and their fields are otherwise ignored for forward compatibility.
func (s Set) Negotiate(r Request) Result {
	unsupported := Result{Status: Unsupported}
	if r.Capability == "" || r.Contribution == "" || r.Method == "" || r.MaxVersion < 1 || r.MaxDeadlineMS < 0 {
		return unsupported
	}
	// This is the host's recognition boundary, not merely a lookup in the extension's declaration. A peer cannot make
	// an unknown feature supported by choosing a high version or by repeating its name in the request.
	if r.Capability != UIActionDeadline {
		return unsupported
	}
	capabilityMatched := false
	methodMatched := false
	var selected Method
	for _, capability := range s {
		if capability.Name != r.Capability {
			continue
		}
		if capabilityMatched {
			// Repeated capabilities are ambiguous even when only one of them contains the requested method.
			return unsupported
		}
		capabilityMatched = true
		for _, method := range capability.Methods {
			if method.Contribution != r.Contribution || method.Name != r.Method {
				continue
			}
			if methodMatched {
				return unsupported
			}
			selected = method
			methodMatched = true
		}
	}
	if !methodMatched || selected.Version < 1 || selected.DeadlineMS < 0 {
		return unsupported
	}
	version := min(selected.Version, r.MaxVersion)
	deadline := selected.DeadlineMS
	if r.MaxDeadlineMS > 0 && deadline > r.MaxDeadlineMS {
		deadline = r.MaxDeadlineMS
	}
	return Result{Status: Supported, Version: version, DeadlineMS: deadline}
}
