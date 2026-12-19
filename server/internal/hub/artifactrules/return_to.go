package artifactrules

import (
	"net/url"
	"strings"
)

// ReturnTo is raw when it is a path under this page (/s/<token>/…, an optional query, nothing that leads
// back into the sign-in routes), else the page's home: sign-in only ever returns to the owner's own page.
func ReturnTo(raw, token string) string {
	home := "/s/" + token + "/"
	if raw == "" || len(raw) > 2048 {
		return home
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || u.Fragment != "" || u.RawPath != "" {
		return home
	}
	rest, ok := strings.CutPrefix(u.Path, home)
	if !ok || strings.ContainsAny(u.Path, "\\") || strings.Contains(u.Path, "//") || PlatformPath(rest) || strings.HasPrefix(rest, "__") {
		return home
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == "." || seg == ".." {
			return home
		}
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return home
		}
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}
