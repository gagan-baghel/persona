package secondopinionadapt

import (
	"context"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

func normalizeFilePath(p string) string {
	if p == "" || strings.ContainsAny(p, "\r\n\x00") {
		return ""
	}
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return ""
		}
	}
	clean := filepath.ToSlash(filepath.Clean(p))
	if clean == "" || clean == "." {
		return ""
	}
	return "file:" + clean
}

// normalizeRepoToken canonicalizes an allowlist entry or git remote origin by stripping credentials,
// scheme, default ports, leading/trailing slashes, and .git suffix so HTTPS/SSH/owner-repo entries compare consistently.
func normalizeRepoToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.ContainsAny(s, "\r\n\x00") {
		return ""
	}
	// Handle scheme URLs first (including file://localhost/... and default ports matching canonicalGitOrigin).
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.RawQuery != "" || u.Fragment != "" {
			return ""
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme == "file" {
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				return ""
			}
			return normalizeFilePath(u.Path)
		}
		if scheme != "https" && scheme != "http" && scheme != "ssh" && scheme != "git" {
			return ""
		}
		host := strings.ToLower(u.Hostname())
		port := u.Port()
		if port != "" &&
			!(scheme == "ssh" && port == "22") &&
			!(scheme == "https" && port == "443") &&
			!(scheme == "http" && port == "80") &&
			!(scheme == "git" && port == "9418") {
			host = net.JoinHostPort(host, port)
		}
		return cleanNetworkRepo(host, u.Path)
	}
	// Preserve bare file: origins and local absolute paths distinctly.
	if len(s) >= 5 && strings.EqualFold(s[:5], "file:") {
		return normalizeFilePath(s[5:])
	}
	if strings.HasPrefix(s, "/") || filepath.IsAbs(s) || (len(s) >= 3 && s[1] == ':' && (s[2] == '/' || s[2] == '\\')) {
		return normalizeFilePath(s)
	}
	if strings.Contains(s, "::") {
		return ""
	}
	// Strip scp-style SSH remotes: [user@]host:owner/repo[.git]
	if at := strings.Index(s, ":"); at > 0 && !strings.Contains(s[:at], "/") {
		hostPart := s[:at]
		repoPart := s[at+1:]
		if _, after, ok := strings.Cut(hostPart, "@"); ok {
			hostPart = after
		}
		return cleanNetworkRepo(hostPart, repoPart)
	}
	// Schemeless [account-<hash>@]host/owner/repo or owner/repo: only strip user@ before the first "/".
	s = strings.ReplaceAll(s, "\\", "/")
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return ""
		}
	}
	if slash := strings.IndexByte(s, '/'); slash > 0 {
		first, rest := s[:slash], s[slash+1:]
		if _, after, ok := strings.Cut(first, "@"); ok {
			first = after
		}
		s = first + "/" + rest
	}
	cleaned := strings.TrimSuffix(strings.Trim(strings.ToLower(path.Clean(s)), "/"), ".git")
	if cleaned == "" || cleaned == "." || strings.Contains(cleaned, "..") {
		return ""
	}
	return cleaned
}

func cleanNetworkRepo(host, repoPath string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	rawPath := strings.ReplaceAll(repoPath, "\\", "/")
	for _, seg := range strings.Split(rawPath, "/") {
		if seg == ".." {
			return ""
		}
	}
	cleaned := strings.TrimSuffix(strings.Trim(strings.ToLower(path.Clean(rawPath)), "/"), ".git")
	if host == "" || cleaned == "" || cleaned == "." || strings.Contains(cleaned, "..") {
		return ""
	}
	return host + "/" + cleaned
}

func isOwnerRepoShorthand(norm string) bool {
	if strings.HasPrefix(norm, "file:") || strings.Count(norm, "/") != 1 {
		return false
	}
	owner, repo, ok := strings.Cut(norm, "/")
	if !ok || owner == "" || repo == "" {
		return false
	}
	return !strings.ContainsAny(owner, ".:")
}

// repoAllowed reports whether a worktree identified by (origin, root) is permitted by allowlist.
// An empty allowlist always fails closed (returns false). No wildcards are accepted.
func repoAllowed(allowlist []string, origin, root string) bool {
	if len(allowlist) == 0 {
		return false
	}
	normOrigin := normalizeRepoToken(origin)
	normRoot := ""
	if strings.TrimSpace(root) != "" {
		normRoot = normalizeRepoToken(root)
	}
	for _, entry := range allowlist {
		norm := normalizeRepoToken(entry)
		if norm == "" || strings.Contains(norm, "*") {
			continue
		}
		if normOrigin != "" {
			if norm == normOrigin {
				return true
			}
			// Only permit exact 2-segment owner/repo shorthand (no host dot/colon)
			// against an exact 3-segment network <host>/<owner>/<repo> origin (never file:).
			if !strings.HasPrefix(normOrigin, "file:") &&
				isOwnerRepoShorthand(norm) &&
				strings.Count(normOrigin, "/") == 2 &&
				strings.HasSuffix(normOrigin, "/"+norm) {
				return true
			}
		}
		if normRoot != "" && norm == normRoot {
			return true
		}
	}
	return false
}

func (p *Client) trackedFiles(ctx context.Context, scope *ReviewScope, paths, allowed []string) ([]proto.WorktreeTrackedFile, error) {
	wt, ok := p.host.SessionWorktree(ctx, scope.machine, scope.session)
	if !ok || wt.MachineID == "" || strings.TrimSpace(wt.Cwd) == "" {
		return nil, reviewDenied
	}
	identity, err := p.host.GitIdentity(ctx, wt.MachineID, wt.Cwd)
	if err != nil || !identity.IsRepo || strings.TrimSpace(identity.Root) == "" || !repoAllowed(allowed, identity.Origin, identity.Root) || !scope.current() {
		return nil, reviewDenied
	}
	result, err := p.host.ReadTrackedFiles(ctx, wt.MachineID, proto.WorktreeReadTrackedParams{Cwd: wt.Cwd, Paths: paths, MaxFileBytes: reviewFileBytes, MaxTotalBytes: reviewFilesBytes})
	if err != nil || identity.Root != result.Root || identity.Origin != result.Origin || !scope.current() {
		return nil, reviewDenied
	}
	return result.Files, nil
}
