package assistantwire

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
)

// DeviceRequest checks a hub relay for a single device role. Answer-only
// credentials may read, and extension credentials never count as devices.
func DeviceRequest(req *http.Request) bool {
	if len(req.Header.Values(RoleHeader)) != 1 || len(req.Header.Values(ExtensionHeader)) != 0 || len(req.Header.Values(DeviceIDHeader)) > 1 {
		return false
	}
	device := strings.TrimSpace(req.Header.Get(DeviceIDHeader))
	if strings.HasPrefix(device, "extension:") || strings.Contains(device, ",") {
		return false
	}
	role := req.Header.Get(RoleHeader)
	return role == "full" || role == "answer" && (req.Method == http.MethodGet || req.Method == http.MethodHead)
}

// CanonicalizeHeader returns a fresh http.Header with every key normalized via
// http.CanonicalHeaderKey and every value slice cloned. When multiple raw keys
// in src collapse to the same canonical key (for example across a rolling
// upgrade or hand-crafted JSON), merging is deterministic: an entry already
// under the exact canonical spelling comes first, followed by remaining raw
// keys in sorted order.
func CanonicalizeHeader(src map[string][]string) http.Header {
	out := make(http.Header, len(src))
	if len(src) == 0 {
		return out
	}
	var collided bool
	for k, v := range src {
		if len(v) == 0 {
			continue
		}
		canon := http.CanonicalHeaderKey(k)
		if _, exists := out[canon]; exists {
			collided = true
			break
		}
		out[canon] = slices.Clone(v)
	}
	if !collided {
		return out
	}
	clear(out)
	type entry struct {
		raw   string
		canon string
		vals  []string
	}
	entries := make([]entry, 0, len(src))
	for k, v := range src {
		if len(v) == 0 {
			continue
		}
		entries = append(entries, entry{
			raw:   k,
			canon: http.CanonicalHeaderKey(k),
			vals:  v,
		})
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if c := cmp.Compare(a.canon, b.canon); c != 0 {
			return c
		}
		aCanon, bCanon := a.raw == a.canon, b.raw == b.canon
		if aCanon != bCanon {
			if aCanon {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.raw, b.raw)
	})
	for _, e := range entries {
		out[e.canon] = append(out[e.canon], e.vals...)
	}
	return out
}

// CanonicalHeader returns p.Header normalized to canonical MIME header keys.
func (p HTTPRequest) CanonicalHeader() http.Header {
	return CanonicalizeHeader(p.Header)
}

// CanonicalHeader returns r.Header normalized to canonical MIME header keys.
func (r HTTPResponse) CanonicalHeader() http.Header {
	return CanonicalizeHeader(r.Header)
}
