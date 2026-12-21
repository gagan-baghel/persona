package update

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// Image is a container image reference (docs/operations/hub-update.md "Docker"): the registry, the repository in it, and the
// tag the compose file runs.
type Image struct {
	Registry string // ghcr.io, registry-1.docker.io, localhost:5000
	Repo     string // owner/persona (library/<name> for Docker Hub's official images)
	Tag      string // latest when none is given
}

// ParseImage reads a reference the way docker does: the first part is a registry only when it looks like a host
// (has a dot or a port, or is localhost); otherwise the image is on Docker Hub. A digest (@sha256:…) is dropped.
func ParseImage(s string) (Image, error) {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[:i]
	}
	if s == "" || strings.ContainsAny(s, " \t") {
		return Image{}, fmt.Errorf("image %q is not a reference", s)
	}
	im := Image{Registry: "docker.io", Tag: "latest"}
	if first, rest, ok := strings.Cut(s, "/"); ok && (strings.ContainsAny(first, ".:") || first == "localhost") {
		im.Registry, s = first, rest
	}
	if i := strings.LastIndex(s, ":"); i > 0 {
		s, im.Tag = s[:i], s[i+1:]
	}
	if s == "" || im.Tag == "" {
		return Image{}, fmt.Errorf("image %q is not a reference", s)
	}
	if im.Registry == "docker.io" {
		im.Registry = "registry-1.docker.io"
		if !strings.Contains(s, "/") {
			s = "library/" + s
		}
	}
	im.Repo = strings.ToLower(s)
	return im, nil
}

// Name is the image without its tag, as written in a compose file (Docker Hub's without the registry).
func (im Image) Name() string {
	if im.Registry == "registry-1.docker.io" {
		return strings.TrimPrefix(im.Repo, "library/")
	}
	return im.Registry + "/" + im.Repo
}

// Pinned says whether the tag names one version, so `docker compose pull` alone never brings a newer one.
func (im Image) Pinned() bool { _, ok := parseVersion(im.Tag); return ok }

func (im Image) base() string {
	host := (&url.URL{Host: im.Registry}).Hostname()
	if host == "localhost" || host == "127.0.0.1" || net.ParseIP(host).Equal(net.IPv6loopback) {
		return "http://" + im.Registry // docker talks plain HTTP to a registry on this machine too
	}
	return "https://" + im.Registry
}

// ErrPrivate: the registry wants credentials for the image (a private package).
var ErrPrivate = errors.New("镜像是私有的，Persona 服务器查不了")

// LatestVersion asks the registry for the image's tags and returns the newest release among them (X.Y.Z, no
// pre-releases, edge or sha-…); "" when it has none. token is a read token for a private image ("" for none).
func LatestVersion(ctx context.Context, client *http.Client, im Image, token string) (string, error) {
	tags, err := listTags(ctx, client, im, token)
	if err != nil {
		return "", err
	}
	best, bestV := "", version{}
	for _, t := range tags {
		v, ok := parseVersion(t)
		if !ok || v.pre != "" {
			continue
		}
		if best == "" || bestV.less(v) {
			best, bestV = t, v
		}
	}
	return strings.TrimPrefix(best, "v"), nil
}

// listTags reads GET /v2/<repo>/tags/list, answering the registry's bearer challenge (an anonymous pull token for a
// public image) and following its pages.
func listTags(ctx context.Context, client *http.Client, im Image, token string) ([]string, error) {
	next := im.base() + "/v2/" + im.Repo + "/tags/list?n=1000"
	bearer := ""
	var tags []string
	for page := 0; next != "" && page < 20; page++ {
		res, err := registryGet(ctx, client, next, bearer)
		if err != nil {
			return nil, err
		}
		if res.StatusCode == http.StatusUnauthorized && bearer == "" {
			challenge := res.Header.Get("Www-Authenticate")
			res.Body.Close()
			if bearer, err = pullToken(ctx, client, challenge, token); err != nil {
				return nil, err
			}
			page--
			continue
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&body)
		res.Body.Close()
		switch {
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
			return nil, ErrPrivate
		case res.StatusCode == http.StatusNotFound:
			return nil, fmt.Errorf("registry 上没有 %s", im.Name())
		case res.StatusCode != http.StatusOK:
			return nil, fmt.Errorf("registry 回了 %d", res.StatusCode)
		case err != nil:
			return nil, fmt.Errorf("registry 的标签列表读不懂：%w", err)
		}
		tags = append(tags, body.Tags...)
		next, err = nextPage(res.Header.Values("Link"), next)
		if err != nil {
			return nil, err
		}
	}
	return tags, nil
}

func registryGet(ctx context.Context, client *http.Client, u, bearer string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	return client.Do(req)
}

var challengeParam = lazyre.New(`(\w+)="([^"]*)"`)

// pullToken answers `Bearer realm="…",service="…",scope="…"`: anonymous, or with token as the password (any user
// name works for ghcr.io and Docker Hub).
func pullToken(ctx context.Context, client *http.Client, challenge, token string) (string, error) {
	kind, params, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(kind, "Bearer") {
		if token != "" {
			return token, nil // a registry with basic auth only: try the token as is
		}
		return "", ErrPrivate
	}
	p := map[string]string{}
	for _, m := range challengeParam.FindAllStringSubmatch(params, -1) {
		p[m[1]] = m[2]
	}
	realm, err := url.Parse(p["realm"])
	if err != nil || realm.Scheme == "" {
		return "", fmt.Errorf("registry 的认证地址不对：%q", p["realm"])
	}
	q := realm.Query()
	for _, k := range []string{"service", "scope"} {
		if p[k] != "" {
			q.Set(k, p[k])
		}
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	if token != "" {
		req.SetBasicAuth("persona", token)
	}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return "", ErrPrivate
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body); err != nil || res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry 没给 token（%d）", res.StatusCode)
	}
	if body.Token == "" {
		body.Token = body.AccessToken
	}
	if body.Token == "" {
		return "", ErrPrivate
	}
	return body.Token, nil
}

// nextPage extracts the RFC 8288 rel="next" target from Link headers, resolves it against current, and enforces
// same-origin so registry bearer credentials are never sent to another host, port, or scheme.
func nextPage(links []string, current string) (string, error) {
	target := findNextLink(links)
	if target == "" {
		return "", nil
	}
	base, err := url.Parse(current)
	if err != nil {
		return "", fmt.Errorf("invalid registry page URL: %w", err)
	}
	ref, err := url.Parse(target)
	if err != nil {
		return "", fmt.Errorf("invalid registry next link %q: %w", target, err)
	}
	resolved := base.ResolveReference(ref)
	if !sameOrigin(base, resolved) {
		return "", fmt.Errorf("registry next link %q leaves origin %s", target, base.Host)
	}
	return resolved.String(), nil
}

func findNextLink(headers []string) string {
	for _, h := range headers {
		if target := parseNextLinkHeader(h); target != "" {
			return target
		}
	}
	return ""
}

func parseNextLinkHeader(s string) string {
	for i := 0; i < len(s); {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == ',') {
			i++
		}
		if i >= len(s) {
			break
		}
		if s[i] != '<' {
			i = skipToLinkComma(s, i)
			continue
		}
		end := strings.IndexByte(s[i+1:], '>')
		if end < 0 {
			break
		}
		uri := strings.TrimSpace(s[i+1 : i+1+end])
		i += end + 2
		seenRel := false
		isNext := false
		for i < len(s) {
			for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			if i >= len(s) {
				break
			}
			if s[i] == ',' {
				i++
				break
			}
			if s[i] != ';' {
				i = skipToLinkComma(s, i)
				break
			}
			i++
			for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			nameStart := i
			for i < len(s) && s[i] != '=' && s[i] != ';' && s[i] != ',' {
				i++
			}
			name := strings.TrimSpace(s[nameStart:i])
			val := ""
			if i < len(s) && s[i] == '=' {
				i++
				for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
					i++
				}
				if i < len(s) && s[i] == '"' {
					i++
					var b strings.Builder
					for i < len(s) && s[i] != '"' {
						if s[i] == '\\' && i+1 < len(s) {
							i++
						}
						b.WriteByte(s[i])
						i++
					}
					if i < len(s) && s[i] == '"' {
						i++
					}
					val = b.String()
				} else {
					valStart := i
					for i < len(s) && s[i] != ';' && s[i] != ',' {
						i++
					}
					val = strings.TrimSpace(s[valStart:i])
				}
			}
			if !seenRel && strings.EqualFold(name, "rel") {
				seenRel = true
				for _, tok := range strings.Fields(val) {
					if strings.EqualFold(tok, "next") {
						isNext = true
						break
					}
				}
			}
		}
		if isNext && uri != "" {
			return uri
		}
	}
	return ""
}

func skipToLinkComma(s string, i int) int {
	inQuotes := false
	inAngle := false
	for i < len(s) {
		switch s[i] {
		case '\\':
			if inQuotes && i+1 < len(s) {
				i += 2
				continue
			}
		case '"':
			if !inAngle {
				inQuotes = !inQuotes
			}
		case '<':
			if !inQuotes {
				inAngle = true
			}
		case '>':
			if !inQuotes {
				inAngle = false
			}
		case ',':
			if !inQuotes && !inAngle {
				return i + 1
			}
		}
		i++
	}
	return i
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil || b.User != nil {
		return false
	}
	sa, sb := strings.ToLower(a.Scheme), strings.ToLower(b.Scheme)
	if (sa != "http" && sa != "https") || sa != sb {
		return false
	}
	ha, hb := a.Hostname(), b.Hostname()
	if ha == "" || hb == "" {
		return false
	}
	if ipA, ipB := net.ParseIP(ha), net.ParseIP(hb); ipA != nil || ipB != nil {
		if ipA == nil || ipB == nil || !ipA.Equal(ipB) {
			return false
		}
	} else if !strings.EqualFold(ha, hb) {
		return false
	}
	return canonicalPort(sa, a.Port()) == canonicalPort(sb, b.Port())
}

func canonicalPort(scheme, port string) string {
	if port != "" {
		return port
	}
	switch scheme {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

// version is X.Y.Z with an optional pre-release (1.3.0-rc1, 0.14.0-beta.10).
// Core segments stay raw ASCII digit strings so comparison never overflows int.
type version struct {
	n   [3]string
	pre string
}

var (
	versionPattern    = lazyre.New(`^v?(\d+)\.(\d+)\.(\d+)(?:-((?:alpha|beta|rc)[^-]*))?$`)
	preReleasePattern = lazyre.New(`^(?:alpha|beta|rc)(?:\.?\d+(?:\.\d+)*)?$`)
)

// parseVersion reads a release version or tag. A build from a branch (git describe: 0.3.0-12-gabc1234-…) is not
// one: it is newer than the tag it starts with, so it cannot be compared.
func parseVersion(s string) (version, bool) { return matchVersion(versionPattern, s) }

// releasePrefix is the release a version starts with: the release itself (0.5.3), or the vX.Y.Z tag git describe
// names a build after, the newest one its code contains (v0.5.3-150-gc0908bfa8-202611141806, deploy.sh).
var releasePrefix = lazyre.New(`^v?(\d+)\.(\d+)\.(\d+)(?:-((?:alpha|beta|rc)[^-]*))?(?:-|$)`)

// releaseIn reads the release a version starts with (releasePrefix); false for one that names none (dev-…,
// master-<commit>-…).
func releaseIn(s string) (version, bool) { return matchVersion(releasePrefix, s) }

func matchVersion(pattern *lazyre.Regexp, s string) (version, bool) {
	m := pattern.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}
	if m[4] != "" && !preReleasePattern.MatchString(m[4]) {
		return version{}, false
	}
	return version{n: [3]string{m[1], m[2], m[3]}, pre: m[4]}, true
}

func (a version) less(b version) bool {
	for i := range 3 {
		if c := compareDecimal(a.n[i], b.n[i]); c != 0 {
			return c < 0
		}
	}
	if a.pre == b.pre || a.pre == "" { // a release comes after its pre-releases
		return false
	}
	if b.pre == "" {
		return true
	}
	return comparePreRelease(a.pre, b.pre) < 0
}

func compareDecimal(a, b string) int {
	a = strings.TrimLeft(a, "0")
	b = strings.TrimLeft(b, "0")
	if len(a) != len(b) {
		return cmp.Compare(len(a), len(b))
	}
	return strings.Compare(a, b)
}

func comparePreRelease(a, b string) int {
	stageA, numsA := splitPreRelease(a)
	stageB, numsB := splitPreRelease(b)
	if c := strings.Compare(stageA, stageB); c != 0 {
		return c
	}
	for i := 0; i < len(numsA) && i < len(numsB); i++ {
		if c := compareDecimal(numsA[i], numsB[i]); c != 0 {
			return c
		}
	}
	return cmp.Compare(len(numsA), len(numsB))
}

func splitPreRelease(pre string) (stage string, nums []string) {
	i := 0
	for i < len(pre) && pre[i] >= 'a' && pre[i] <= 'z' {
		i++
	}
	stage = pre[:i]
	rest := strings.TrimPrefix(pre[i:], ".")
	if rest == "" {
		return stage, nil
	}
	return stage, strings.Split(rest, ".")
}

// NewerVersion says whether release latest is newer than the running version; false when either is not a release
// version (a branch build cannot tell).
func NewerVersion(latest, running string) bool {
	l, ok1 := parseVersion(latest)
	r, ok2 := parseVersion(running)
	return ok1 && ok2 && r.less(l)
}

// AtLeastVersion says whether running is a release version at or above minimum; false when either value is not a
// release version, so branch and development builds fail closed instead of being ordered.
func AtLeastVersion(running, minimum string) bool {
	r, ok1 := parseVersion(running)
	m, ok2 := parseVersion(minimum)
	return ok1 && ok2 && !r.less(m)
}
