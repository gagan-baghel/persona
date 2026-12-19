// Package repositorywire owns the shared repository identity and task binding
// contract. It performs pure validation, without Git, network or Manager state.
package repositorywire

import (
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type Identity struct {
	Provider     string `json:"provider"`
	InstanceURL  string `json:"instance_url"`
	Path         string `json:"path"`
	CanonicalURL string `json:"canonical_url"`
}

var ErrRemote = errors.New("invalid repository remote")

// ReferenceProvider identifies an address saved without a provider.
const ReferenceProvider = "reference"

// ParseReference normalizes an HTTPS or Git SSH repository root without consulting a provider.
func ParseReference(remote string) (Identity, error) { return parse(remote, "", true) }

// Parse accepts web and git SSH references. Provider-specific page boundaries
// determine the repository root; GitLab namespaces are never truncated to two
// segments. A reference provider accepts repository roots without a provider check. No network runs here.
func Parse(remote, provider string) (Identity, error) {
	if provider == ReferenceProvider {
		return ParseReference(remote)
	}
	return parse(remote, provider, false)
}

func parse(remote, provider string, reference bool) (Identity, error) {
	bad := func() (Identity, error) { return Identity{}, ErrRemote }
	if len(remote) > 2048 || remote == "" || strings.ContainsAny(remote, " \t\r\n\\") {
		return bad()
	}
	if strings.HasPrefix(remote, "git@") && !strings.Contains(remote, "://") {
		address := strings.TrimPrefix(remote, "git@")
		host, path, ok := strings.Cut(address, ":")
		if reference && strings.HasPrefix(address, "[") {
			host, path, ok = strings.Cut(address, "]:")
			host += "]"
		}
		if !ok || strings.ContainsAny(host, "/@") {
			return bad()
		}
		if reference {
			path = strings.TrimPrefix(path, "/")
		}
		remote = "ssh://git@" + host + "/" + path
	}
	u, err := url.Parse(remote)
	if err != nil || u.Opaque != "" || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return bad()
	}
	if reference && (u.Scheme == "http" || u.RawQuery != "" || u.ForceQuery || strings.Contains(remote, "#")) {
		return bad()
	}
	switch u.Scheme {
	case "http", "https":
		if u.User != nil {
			return bad()
		}
		query, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return bad()
		}
		for key := range query {
			if slices.Contains([]string{"token", "access_token", "private_token", "auth", "authorization", "password", "api_key", "apikey", "signature"}, strings.ToLower(key)) {
				return bad()
			}
		}
	case "ssh":
		if u.User == nil || u.User.String() != "git" || u.RawQuery != "" || u.Fragment != "" {
			return bad()
		}
	default:
		return bad()
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.HasSuffix(host, ".") || len(host) > 253 ||
		strings.HasPrefix(u.Host, "[") != strings.Contains(host, ":") {
		return bad()
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else if !validDNSHost(host) || reference && numericFinalLabel(host) {
		return bad()
	}
	port, scheme := u.Port(), u.Scheme
	if scheme == "ssh" {
		alternative := host == "ssh.github.com" || host == "altssh.gitlab.com"
		if port != "" && port != "22" && !(alternative && port == "443") &&
			(!reference || !validRemotePort(port, 1)) {
			return bad()
		}
		if host == "ssh.github.com" {
			host = "github.com"
		} else if host == "altssh.gitlab.com" {
			host = "gitlab.com"
		}
		scheme, port = "https", ""
	} else if host == "ssh.github.com" || host == "altssh.gitlab.com" {
		return bad()
	}
	api := host == "api.github.com"
	if host == "www.github.com" || api {
		host = "github.com"
	}
	defaultPort := map[string]string{"http": "80", "https": "443"}[scheme]
	if port != "" && port != defaultPort {
		minimum := 1024
		if reference {
			minimum = 1
		}
		if !validRemotePort(port, minimum) {
			return bad()
		}
	} else {
		port = ""
	}
	// Public web links have one HTTPS identity. Self-hosted HTTP and ports are
	// kept exactly as supplied; an SSH port never implies a web/API port.
	if (host == "github.com" || host == "gitlab.com") && port == "" {
		scheme = "https"
	}
	authority := host
	if strings.Contains(host, ":") {
		authority = "[" + host + "]"
	}
	if port != "" {
		authority = net.JoinHostPort(host, port)
	}
	known := ""
	switch host {
	case "github.com":
		known = "github"
	case "gitlab.com":
		known = "gitlab"
	}
	if provider == "" {
		provider = known
	}
	if !reference && (provider != "github" && provider != "gitlab" && provider != GenericProvider || known != "" && provider != known) {
		return bad()
	}
	// Validate before trimming pages, including encoded traversal that browsers
	// would otherwise normalize away. Encoded filenames on a subpage are fine.
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." || strings.ContainsAny(part, "\\\x00\r\n") {
			return bad()
		}
	}
	path := strings.TrimSuffix(strings.TrimPrefix(u.EscapedPath(), "/"), "/")
	parts := strings.Split(path, "/")
	if api {
		if reference || len(parts) < 3 || parts[0] != "repos" {
			return bad()
		}
		parts = parts[1:]
	}
	if !reference && u.Scheme != "ssh" {
		if provider == "github" && len(parts) > 2 {
			if !slices.Contains(strings.Fields("tree blob raw blame commit commits pull pulls issues actions releases tags branches compare discussions wiki projects settings security network deployments packages graphs stargazers watchers forks"), parts[2]) {
				return bad()
			}
			parts = parts[:2]
		} else if provider == "gitlab" {
			if index := slices.Index(parts, "-"); index >= 0 {
				parts = parts[:index]
			}
		} else if provider == GenericProvider && len(parts) >= 4 && isGenericLinkSegment(parts[len(parts)-2]) {
			parts = parts[:len(parts)-2]
		}
	}
	path = rootPath(parts, provider)
	if path == "" {
		return bad()
	}
	if reference {
		provider = ReferenceProvider
	}
	instance := scheme + "://" + authority
	return Identity{Provider: provider, InstanceURL: instance, Path: path, CanonicalURL: instance + "/" + path}, nil
}

func validDNSHost(host string) bool {
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

// Browsers interpret a numeric final label as an IPv4 address.
func numericFinalLabel(host string) bool {
	label := host[strings.LastIndexByte(host, '.')+1:]
	if hex, ok := strings.CutPrefix(label, "0x"); ok {
		return strings.Trim(hex, "0123456789abcdef") == ""
	}
	return strings.Trim(label, "0123456789") == ""
}

func validRemotePort(port string, minimum int) bool {
	n, err := strconv.Atoi(port)
	return err == nil && n >= minimum && n <= 65535 && strconv.Itoa(n) == port
}

func rootPath(parts []string, provider string) string {
	if len(parts) == 0 || provider == "github" && len(parts) != 2 || (provider == "gitlab" || provider == GenericProvider) && len(parts) < 2 {
		return ""
	}
	last := parts[len(parts)-1]
	if strings.HasSuffix(strings.ToLower(last), ".git") {
		parts[len(parts)-1] = last[:len(last)-4]
	}
	path := strings.Join(parts, "/")
	if !PlainPath(path, 20) || strings.HasSuffix(strings.ToLower(path), ".git") {
		return ""
	}
	if provider == "" {
		if strings.Contains("/"+path, "/-/") {
			return ""
		}
		return path // a custom host can distinguish paths by case
	}
	for _, part := range parts {
		if strings.HasSuffix(strings.ToLower(part), ".git") || strings.HasPrefix(part, "-") ||
			strings.HasPrefix(part, ".") || strings.Contains(part, "~") {
			return ""
		}
	}
	return strings.ToLower(path)
}
