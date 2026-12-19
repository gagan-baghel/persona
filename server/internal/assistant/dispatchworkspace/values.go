package dispatchworkspace

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Slug is a Space slug. The zero Slug is no Space; ParseSlug never makes one.
type Slug struct{ slug string }

// ParseSlug is the slug raw names; empty text is invalid.
func ParseSlug(raw string) (out outcome.Of[Slug, Fail]) {
	if parts := slugRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Slug{slug: raw})
}

func slugRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "dispatchworkspace.slug.empty", "space")
}

// Wire is the slug as the wire carries it. Adapters only.
func (x Slug) Wire() string { return x.slug }

// Path is a path as the caller spelled it. The zero Path is the empty path, meaning that the caller omitted cwd;
// ParsePath keeps that zero rather than rejecting it.
type Path struct{ path string }

// ParsePath is raw as a working-directory hint. An empty string is the meaningful absence of a hint.
func ParsePath(raw string) (out outcome.Of[Path, Fail]) {
	return out.Ok(Path{path: raw})
}

// Wire is the path as the wire carries it. Adapters only.
func (x Path) Wire() string { return x.path }

// Directory is an absolute Space directory on the host. The zero Directory is unknown; ParseDirectory never makes one.
type Directory struct{ directory string }

// ParseDirectory is the Space root raw names; empty text is invalid.
func ParseDirectory(raw string) (out outcome.Of[Directory, Fail]) {
	if parts := directoryRule(nil, raw); len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Directory{directory: raw})
}

func directoryRule(parts []fail.Invalid, raw string) []fail.Invalid {
	return wrong(parts, strings.TrimSpace(raw) != "", "dispatchworkspace.directory.empty", "space.directory")
}

// Wire is the directory as the wire carries it. Adapters only.
func (x Directory) Wire() string { return x.directory }

// Subpath is a clean relative path inside a Space. The zero Subpath is the Space's default output directory.
type Subpath struct{ subpath string }

// ParseSubpath validates raw as the relative path a task may write below its Space. Empty selects the default output
// directory. Parent traversal, the Space control directories and the Space instruction files are refused.
func ParseSubpath(raw string) (out outcome.Of[Subpath, Fail]) {
	if raw == "" {
		return out.Ok(Subpath{})
	}
	var parts []fail.Invalid
	clean := strings.ReplaceAll(raw, `\`, "/")
	parts = wrong(parts, !strings.HasPrefix(clean, "/"), "dispatchworkspace.subpath.absolute", "target.subpath")
	parts = wrong(parts, cleanPOSIX(clean) == clean && clean != ".", "dispatchworkspace.subpath.unclean", "target.subpath")
	for _, segment := range strings.Split(clean, "/") {
		switch strings.ToLower(segment) {
		case "..":
			parts = wrong(parts, false, "dispatchworkspace.subpath.parent", "target.subpath")
		case ".space", ".claude", ".agents":
			parts = wrong(parts, false, "dispatchworkspace.subpath.control", "target.subpath")
		case "claude.md", "agents.md", "space.md":
			parts = wrong(parts, false, "dispatchworkspace.subpath.instructions", "target.subpath")
		}
	}
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Subpath{subpath: clean})
}

// Wire is the relative path as the wire carries it. Adapters only.
func (x Subpath) Wire() string { return x.subpath }

// cleanPOSIX normalizes slash-separated paths without importing the host path package: a core computes only from
// its arguments, and the same text must decide on every platform.
func cleanPOSIX(p string) string {
	if p == "" {
		return "."
	}
	rooted := p[0] == '/'
	rootPrefix := "/"
	if strings.HasPrefix(p, "//") {
		rootPrefix = "//" // keep a UNC share's double leading slash
	}
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		switch part {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 && out[len(out)-1] != ".." {
				out = out[:len(out)-1]
			} else if !rooted {
				out = append(out, "..")
			}
		default:
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		if rooted {
			return rootPrefix
		}
		return "."
	}
	if rooted {
		return rootPrefix + strings.Join(out, "/")
	}
	return strings.Join(out, "/")
}
