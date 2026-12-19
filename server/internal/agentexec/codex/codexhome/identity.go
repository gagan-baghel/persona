package codexhome

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sync"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/proto"
)

var codexHomeTags sync.Map // home string -> 12-char sha256 hex prefix

// CodexHomeTag returns the memoized 12-character hex SHA-256 prefix for a Codex home directory path.
func CodexHomeTag(home string) string {
	if tag, ok := codexHomeTags.Load(home); ok {
		return tag.(string)
	}
	h := sha256.Sum256([]byte(home))
	tag := hex.EncodeToString(h[:6])
	codexHomeTags.Store(home, tag)
	return tag
}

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
