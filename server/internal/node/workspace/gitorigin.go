package workspace

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/localpath"
)

// CanonicalGitOrigin treats standard SSH and HTTPS transports as the same host/path, discarding credentials.
// A custom SSH account can name another home directory, so it stays distinct through a non-reversible digest.
func CanonicalGitOrigin(remote, root string) string {
	if remote == "" || strings.ContainsAny(remote, "\r\n\x00") {
		return ""
	}
	if !strings.Contains(remote, "://") {
		if strings.Contains(remote, "::") {
			return ""
		}
		if at := strings.Index(remote, ":"); at > 0 && !filepath.IsAbs(remote) {
			prefix, repository := remote[:at], remote[at+1:]
			if strings.Contains(prefix, "/") || repository == "" {
				return ""
			}
			user, host := "", prefix
			if before, after, ok := strings.Cut(prefix, "@"); ok {
				user, host = before, after
			}
			return GitNetworkOrigin(host, repository, user)
		}
		if !filepath.IsAbs(remote) {
			remote = filepath.Join(root, remote)
		}
		return "file:" + localpath.ResolveExisting(remote, filepath.EvalSymlinks)
	}
	u, err := url.Parse(remote)
	if err != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	if u.Scheme == "file" {
		if u.Host != "" && u.Host != "localhost" {
			return ""
		}
		return "file:" + localpath.ResolveExisting(u.Path, filepath.EvalSymlinks)
	}
	if u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "ssh" && u.Scheme != "git" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port != "" && !(u.Scheme == "ssh" && port == "22") && !(u.Scheme == "https" && port == "443") && !(u.Scheme == "http" && port == "80") && !(u.Scheme == "git" && port == "9418") {
		host = net.JoinHostPort(host, port)
	}
	user := ""
	if u.Scheme == "ssh" && u.User != nil {
		user = u.User.Username()
	}
	return GitNetworkOrigin(host, u.Path, user)
}

// GitNetworkOrigin canonicalizes a network git host/path and digests a custom SSH account.
func GitNetworkOrigin(host, repository, user string) string {
	host = strings.ToLower(host)
	repository = strings.TrimSuffix(strings.TrimSuffix(strings.Trim(repository, "/"), "/"), ".git")
	if host == "" || repository == "" || path.Clean(repository) != repository || strings.ContainsAny(host+repository, "\r\n\x00?#") {
		return ""
	}
	principal := ""
	if user != "" && user != "git" {
		digest := sha256.Sum256([]byte(user))
		principal = fmt.Sprintf("account-%x@", digest[:16])
	}
	return principal + host + "/" + repository
}
