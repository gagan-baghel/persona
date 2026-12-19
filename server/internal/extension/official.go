package extension

import (
	"net/url"
	"path"
	"strings"
)

// OfficialMarket is the market every hub has without adding it (docs/extensions/extensions.md "Official marketplace", #2351): the public
// repository nwverse/persona-extensions. Its public key is pinned at compile time, never trusted on first use.
// Signatures embedded in persona-extensions.json cover the exact UTF-8 bytes of its decoded payload string,
// without trimming or re-marshaling.
type OfficialMarket struct {
	Spec       string
	SigningKey string
	// PreviousSigningKeys lists only retired official pins approved for replacement by SigningKey.
	// An empty list leaves every existing pin unchanged, including keys chosen by the owner.
	PreviousSigningKeys []string
}

// Official is the official market; a zero OfficialMarket means none (tests).
var Official = OfficialMarket{
	Spec:                "github:nwverse/persona-extensions",
	SigningKey:          "ed25519:+J+9FsfWHflg/wLLB3FYK32UGGNBUDPwSb64LtprtZ4=",
	PreviousSigningKeys: []string{"ed25519:hcYSzYZjIC0RZYSnQFf9WQvtdFwRoH/d1kILFWNkNmc="},
}

// Is whether spec is this market's repository, however it was written (github:…, https://github.com/…, git:…, with
// or without a branch): one the owner added by hand is the official one, not a second copy.
func (o OfficialMarket) Is(spec string) bool {
	if o.Spec == "" {
		return false
	}
	want, err := ParseMarket(o.Spec)
	if err != nil || want.Kind != "github" {
		return false
	}
	got, err := ParseMarket(spec)
	if err != nil {
		return false
	}
	if got.Kind == "github" {
		return strings.EqualFold(got.Owner, want.Owner) && strings.EqualFold(got.Repo, want.Repo)
	}
	if got.Kind == "git" {
		host, repoPath, ok := gitHostPath(got.URL)
		if !ok || (host != "github.com" && host != "ssh.github.com") {
			return false
		}
		clean := strings.Trim(path.Clean("/"+repoPath), "/")
		return strings.EqualFold(trimGitSuffix(clean), want.Owner+"/"+want.Repo)
	}
	return false
}

func normalizeDNSName(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func gitHostPath(raw string) (host, repoPath string, ok bool) {
	if strings.Contains(raw, "://") {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" {
			return "", "", false
		}
		return normalizeDNSName(u.Hostname()), u.Path, true
	}
	before, rest, hasColon := strings.Cut(raw, ":")
	if !hasColon {
		return "", "", false
	}
	_, h, hasAt := strings.Cut(before, "@")
	if !hasAt || h == "" {
		return "", "", false
	}
	return normalizeDNSName(h), rest, true
}

func trimGitSuffix(s string) string {
	if len(s) >= 4 && strings.EqualFold(s[len(s)-4:], ".git") {
		return s[:len(s)-4]
	}
	return s
}
