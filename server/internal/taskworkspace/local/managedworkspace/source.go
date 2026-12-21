package managedworkspace

import (
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"unicode"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
)

// SourceAllowed checks a frozen source without requiring its provider to still be installed.
func SourceAllowed(identity repository.Identity, cloneURL string, localAllowed func(string) bool) bool {
	if cloneURL == "" || len(cloneURL) > 4096 || strings.ContainsFunc(cloneURL, unicode.IsControl) {
		return false
	}
	if repository.IsCustomProvider(identity.Provider) {
		u, err := url.Parse(identity.InstanceURL)
		if err != nil || u.Hostname() == "" {
			return false
		}
		checked, err := repository.CheckParseAnswer(repository.ProviderInfo{ID: identity.Provider, Hosts: []string{u.Hostname()}},
			repository.ParseAnswer{InstanceURL: identity.InstanceURL, Path: identity.Path, CanonicalURL: identity.CanonicalURL})
		if err != nil || checked.Identity != identity {
			return false
		}
	} else {
		parsed, err := repository.Parse(identity.CanonicalURL, identity.Provider)
		if err != nil || parsed != identity {
			return false
		}
	}
	local := cloneURL
	if strings.HasPrefix(cloneURL, "file://") {
		u, err := url.Parse(cloneURL)
		if err != nil || u.Host != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
		local = u.Path
	}
	if filepath.IsAbs(local) {
		return localAllowed(local)
	}
	_, err := repository.CloneTransport(cloneURL, identity)
	return err == nil
}

// requestedRemoteRef turns a normalized request into the ref to query upstream.
func requestedRemoteRef(ref repository.RequestedRef) string {
	switch ref.Kind {
	case "default", "commit":
		return "HEAD"
	case "branch":
		return "refs/heads/" + strings.TrimPrefix(ref.Value, "refs/heads/")
	case "tag":
		return "refs/tags/" + strings.TrimPrefix(ref.Value, "refs/tags/")
	default:
		return ref.Value
	}
}

// ParseAdvertisement reads the requested ref and its object from ls-remote.
func ParseAdvertisement(listing, requested string) (ref, oid string) {
	ref = requested
	for _, line := range strings.Split(listing, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == requested {
			oid = fields[0]
		}
		if requested == "HEAD" && len(fields) == 3 && fields[0] == "ref:" && fields[2] == "HEAD" && strings.HasPrefix(fields[1], "refs/heads/") {
			ref = fields[1]
		}
	}
	return ref, oid
}

// ResolveUpstream resolves the normalized ref against what the upstream advertises.
func ResolveUpstream(ref repository.RequestedRef, list func(option, ref string) (string, error)) (resolved, advertised, code string) {
	requested := requestedRemoteRef(ref)
	listing, err := list("--symref", requested)
	if err != nil {
		return "", "", FetchErrorCode(err, "source_unavailable")
	}
	resolved, advertised = ParseAdvertisement(listing, requested)
	if ref.Kind == "default" && resolved == "HEAD" {
		if listing == "" {
			heads, err := list("--heads", "")
			if err != nil {
				return "", "", FetchErrorCode(err, "source_unavailable")
			}
			if heads == "" {
				return "", "", "no_commits"
			}
		}
		return "", "", "default_branch_unresolved"
	}
	if ref.Kind == "commit" {
		if advertised != "" && len(advertised) != len(ref.Value) {
			return "", "", "ref_not_found"
		}
		return ref.Value, ref.Value, ""
	}
	if advertised == "" {
		return "", "", "ref_not_found"
	}
	return resolved, advertised, ""
}

// ResolveMirrorRef reads the requested ref from the locked mirror.
func ResolveMirrorRef(ctx context.Context, path, defaultRef string, ref repository.RequestedRef) (resolved, commit string) {
	resolved = requestedRemoteRef(ref)
	switch ref.Kind {
	case "default":
		resolved = defaultRef
		if resolved == "" {
			return "", ""
		}
	case "commit":
		resolved = ref.Value
	}
	commit, err := ReadGit(ctx, path, "rev-parse", "--verify", resolved+"^{commit}")
	if err != nil || ref.Kind == "commit" && commit != resolved {
		return resolved, ""
	}
	return resolved, commit
}

// FetchErrorCode preserves timeout errors across Git transports.
func FetchErrorCode(err error, fallback string) string {
	var timeout interface{ Timeout() bool }
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return "source_fetch_timeout"
	}
	return fallback
}
