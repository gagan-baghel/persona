package codexhome

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/proto"
)

// ControlEndpoint is the default Unix control socket endpoint for home.
func ControlEndpoint(home string) string {
	if home == "" {
		return ""
	}
	return "unix://" + filepath.Join(home, "app-server-control", "app-server-control.sock")
}

// ResolvedEndpoint normalizes a process --listen endpoint; standalone CLIs, stdio app-servers and disabled listeners
// have no remote endpoint.
func ResolvedEndpoint(home, endpoint, control string) string {
	if endpoint == "" || endpoint == "stdio://" || endpoint == "off" {
		return ""
	}
	if endpoint == "unix://" {
		return control
	}
	return endpoint
}

// CanonicalHome expands and cleans a Codex home, optionally resolving it through a list pass cache.
func CanonicalHome(home, base string, realPath func(string) string) string {
	p := localpath.StripWinExtendedPath(proto.ExpandHome(home, base))
	if !filepath.IsAbs(p) {
		return ""
	}
	p = filepath.Clean(p)
	if realPath != nil {
		return realPath(p)
	}
	return p
}

// SourceID keeps the legacy home's raw thread ids and gives every other home a stable opaque id.
func SourceID(home, raw, legacy string) string {
	if home == legacy {
		return raw
	}
	h := sha256.Sum256([]byte(compat.CodexHashPrefix() + home + "\x00" + raw))
	return "c0de-" + hex.EncodeToString(h[:16])
}
