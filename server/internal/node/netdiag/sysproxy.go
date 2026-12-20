package netdiag

import (
	"cmp"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// System-proxy and login-shell-proxy discovery, validation and environment merging. The OS/shell IO that
// reads these settings stays in the node root (sysproxy.go and its platform readers); this file holds the
// pure parsing, allowlisting and env-merge core so the rules are testable without a host and shared by
// the node command layer.

const (
	// LoopbackNoProxy keeps companion <-> agy acp loopback RPC/HTTP and local gate proxies off any system proxy.
	LoopbackNoProxy = "localhost,127.0.0.1,::1"
	ShellProxyBegin = "\x01persona-shell-proxy-begin\x01"
	ShellProxyEnd   = "\x01persona-shell-proxy-end\x01"
	// ShellProxyMaxOutput bounds stdout retained from the login-shell probe so noisy rc loops cannot balloon memory.
	ShellProxyMaxOutput = 1 << 20
)

// SystemProxy holds validated OS-level proxy URLs and NO_PROXY exceptions.
type SystemProxy struct {
	HTTP                   string
	HTTPS                  string
	SOCKS                  string
	Exceptions             []string
	ExcludeSimpleHostnames bool
}

// HasProxy reports whether any manual proxy URL is set.
func (p SystemProxy) HasProxy() bool {
	return p.HTTP != "" || p.HTTPS != "" || p.SOCKS != ""
}

// ApplySystemProxyEnv merges validated system proxy settings into base without mutating base.
func ApplySystemProxyEnv(base []string, p SystemProxy) []string {
	if !p.HasProxy() || HasExplicitProxyEnv(base) {
		return base
	}
	env := slices.Clone(base)
	if p.HTTP != "" {
		env = SetEnvVar(env, "HTTP_PROXY", p.HTTP)
		env = SetEnvVar(env, "http_proxy", p.HTTP)
	}
	if p.HTTPS != "" {
		env = SetEnvVar(env, "HTTPS_PROXY", p.HTTPS)
		env = SetEnvVar(env, "https_proxy", p.HTTPS)
	}
	if p.SOCKS != "" {
		env = SetEnvVar(env, "ALL_PROXY", p.SOCKS)
		env = SetEnvVar(env, "all_proxy", p.SOCKS)
	}
	noProxy := MergeNoProxy(LastEnvValue(env, "NO_PROXY"), LastEnvValue(env, "no_proxy"))
	noProxy = MergeNoProxy(noProxy, LoopbackNoProxy)
	if len(p.Exceptions) > 0 {
		noProxy = MergeNoProxy(noProxy, strings.Join(p.Exceptions, ","))
	}
	if p.ExcludeSimpleHostnames {
		if host := SimpleGatewayHost(LastEnvValue(env, "GOOGLE_GEMINI_BASE_URL")); host != "" {
			noProxy = MergeNoProxy(noProxy, host)
		}
	}
	env = SetEnvVar(env, "NO_PROXY", noProxy)
	env = SetEnvVar(env, "no_proxy", noProxy)
	return env
}

// HasExplicitProxyEnv reports whether env explicitly names any HTTP/HTTPS/ALL proxy variable, even with an empty
// value (e.g. a launchd plist or managed launcher clearing a proxy with `HTTPS_PROXY=`).
func HasExplicitProxyEnv(env []string) bool {
	for _, kv := range env {
		k, _, ok := strings.Cut(kv, "=")
		if ok && slices.Contains(ProxyVars, k) {
			return true
		}
	}
	return false
}

// LastEnvValue returns the last value set for exact variable name key in env, or "" if absent.
func LastEnvValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if v, ok := strings.CutPrefix(env[i], prefix); ok {
			return v
		}
	}
	return ""
}

// SetEnvVar returns a new slice with key set to value, deduplicating any repeated entries for key.
func SetEnvVar(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			if !replaced {
				out = append(out, prefix+value)
				replaced = true
			}
			continue
		}
		out = append(out, kv)
	}
	if !replaced {
		out = append(out, prefix+value)
	}
	return out
}

// MergeNoProxy is two bypass lists as one, each host once (the first's order first); "*" in either is all of them.
func MergeNoProxy(a, b string) string {
	var out []string
	seen := map[string]bool{}
	for _, h := range strings.FieldsFunc(a+","+b, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
		if h == "*" {
			return "*"
		}
		if k := strings.ToLower(h); !seen[k] {
			seen[k] = true
			out = append(out, h)
		}
	}
	return strings.Join(out, ",")
}

// SimpleGatewayHost extracts a validated single-label hostname (no dots, not an IP) from a configured gateway URL,
// used when macOS `ExcludeSimpleHostnames` is enabled so local single-label gateways stay direct.
func SimpleGatewayHost(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if host == "" || strings.ContainsAny(host, ".:") || !IsValidHostname(host) {
		return ""
	}
	return host
}

// ParseScutilProxy parses the text output of macOS `/usr/sbin/scutil --proxy`.
// Only top-level HTTP/HTTPS/SOCKS entries and top-level `ExceptionsList` entries are read; nested dictionaries such
// as `__SCOPED__` are ignored so per-interface overrides cannot clobber top-level values. When PAC or WPAD is
// enabled (`ProxyAutoConfigEnable` or `ProxyAutoDiscoveryEnable`), manual proxies are skipped because macOS routes
// through PAC first.
func ParseScutilProxy(out string) SystemProxy {
	top := map[string]string{}
	var rawExceptions []string

	depth := 0
	inExceptions := false
	for _, rawLine := range strings.Split(out, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.Trim(line, " \t")
		if trimmed == "" {
			continue
		}
		if trimmed == "}" {
			if depth > 0 {
				depth--
			}
			if depth < 2 {
				inExceptions = false
			}
			continue
		}
		if depth == 0 {
			if strings.HasSuffix(trimmed, "{") && !strings.HasSuffix(trimmed, "{}") {
				depth = 1
			}
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			if strings.HasSuffix(trimmed, "{") && !strings.HasSuffix(trimmed, "{}") {
				depth++
			}
			continue
		}
		key := strings.Trim(k, " \t")
		val := strings.Trim(v, " \t")
		if strings.HasSuffix(val, "{") && !strings.HasSuffix(val, "{}") {
			depth++
			if depth == 2 && key == "ExceptionsList" && strings.HasPrefix(val, "<array>") {
				inExceptions = true
			}
			continue
		}
		if depth == 1 {
			if !strings.HasSuffix(val, "{}") {
				top[key] = val
			}
			continue
		}
		if depth == 2 && inExceptions && IsASCIIUint(key) && val != "" {
			rawExceptions = append(rawExceptions, val)
		}
	}

	if top["ProxyAutoConfigEnable"] == "1" || top["ProxyAutoDiscoveryEnable"] == "1" {
		return SystemProxy{}
	}

	var p SystemProxy
	if top["HTTPEnable"] == "1" {
		p.HTTP = FormatProxyURL("http", top["HTTPProxy"], top["HTTPPort"])
	}
	if top["HTTPSEnable"] == "1" {
		// macOS "Secure Web Proxy (HTTPS)" uses HTTP CONNECT on the configured proxy host:port.
		p.HTTPS = FormatProxyURL("http", top["HTTPSProxy"], top["HTTPSPort"])
	}
	if top["SOCKSEnable"] == "1" {
		p.SOCKS = FormatProxyURL("socks5h", top["SOCKSProxy"], top["SOCKSPort"])
	}
	p.ExcludeSimpleHostnames = top["ExcludeSimpleHostnames"] == "1"
	if len(rawExceptions) > 0 {
		seen := make(map[string]bool, len(rawExceptions))
		for _, item := range rawExceptions {
			norm := NormalizeNoProxyException(item)
			if norm == "" {
				continue
			}
			low := strings.ToLower(norm)
			if !seen[low] {
				seen[low] = true
				p.Exceptions = append(p.Exceptions, norm)
			}
		}
	}
	return p
}

// FormatProxyURL validates host and port and builds `<scheme>://<host>:<port>` (bracketing IPv6 literals).
// Returns "" on any invalid host, invalid port, or control/URL-breaking character.
func FormatProxyURL(scheme, rawHost, rawPort string) string {
	host := strings.Trim(rawHost, " \t")
	portStr, ok := ParseValidPort(strings.Trim(rawPort, " \t"))
	if !ok || host == "" || HasUnsafeASCII(host) {
		return ""
	}
	bracketed := strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]")
	if bracketed {
		host = host[1 : len(host)-1]
		if host == "" {
			return ""
		}
	}
	var formattedHost string
	if addr, err := netip.ParseAddr(host); err == nil {
		if bracketed && !addr.Is6() {
			return ""
		}
		if addr.Is6() && addr.Zone() != "" {
			if !IsValidIPv6Zone(addr.Zone()) {
				return ""
			}
			formattedHost = addr.WithZone("").String() + "%25" + addr.Zone()
		} else {
			formattedHost = addr.String()
		}
	} else {
		if bracketed || !IsValidHostname(host) {
			return ""
		}
		formattedHost = host
	}
	rawURL := scheme + "://" + net.JoinHostPort(formattedHost, portStr)
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != scheme || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return rawURL
}

// NormalizeNoProxyException converts one macOS scutil `ExceptionsList` item into a safe `NO_PROXY` token, or "" to
// drop macOS-specific tokens (`<local>`), bare exact domains (which Go's `NO_PROXY` would silently widen to match all
// subdomains), and malformed entries. Only wildcard suffixes (`*.domain` / `.domain`), `*`, IP literals/CIDRs, and
// `localhost` are exported.
func NormalizeNoProxyException(raw string) string {
	return NormalizeNoProxyToken(raw, false)
}

// NormalizeNoProxyToken validates and normalizes one `NO_PROXY` token using a strict allowlist of `*`, IP literals,
// CIDRs (including macOS shorthand IPv4 CIDRs), optional `:port`, wildcard suffixes (`*.domain` -> `.domain`),
// `localhost`, and—when allowBareHost is true—bare hostnames/domains (as written in shell `NO_PROXY`).
func NormalizeNoProxyToken(raw string, allowBareHost bool) string {
	s := strings.Trim(raw, " \t")
	if s == "" || strings.EqualFold(s, "<local>") {
		return ""
	}
	if s == "*" {
		return "*"
	}
	if HasUnsafeASCII(s) || strings.ContainsAny(s, ",;'\"\\<>@?=#") {
		return ""
	}
	if strings.Contains(s, "/") {
		if _, err := netip.ParsePrefix(s); err == nil {
			return s
		}
		if expanded, ok := ExpandShorthandIPv4CIDR(s); ok {
			return expanded
		}
		return ""
	}
	if strings.HasPrefix(s, "*.") {
		s = s[1:]
	}
	if strings.Contains(s, "*") {
		return ""
	}
	validHost := func(h string) bool {
		if allowBareHost {
			return IsValidShellNoProxyHost(h)
		}
		return IsValidNoProxySuffixOrLocalhost(h)
	}
	if strings.HasPrefix(s, "[") {
		if strings.HasSuffix(s, "]") {
			inner := s[1 : len(s)-1]
			if addr, err := netip.ParseAddr(inner); err == nil && addr.Is6() && addr.Zone() == "" {
				return addr.String()
			}
			return ""
		}
		host, port, err := net.SplitHostPort(s)
		if err != nil {
			return ""
		}
		portStr, ok := ParseValidPort(port)
		if !ok {
			return ""
		}
		if addr, err := netip.ParseAddr(host); err == nil && addr.Is6() && addr.Zone() == "" {
			return net.JoinHostPort(addr.String(), portStr)
		}
		return ""
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		if addr.Zone() != "" {
			return ""
		}
		return addr.String()
	}
	if strings.Contains(s, ":") {
		host, port, err := net.SplitHostPort(s)
		if err != nil {
			return ""
		}
		portStr, ok := ParseValidPort(port)
		if !ok {
			return ""
		}
		if addr, err := netip.ParseAddr(host); err == nil && addr.Is4() {
			return net.JoinHostPort(addr.String(), portStr)
		}
		if validHost(host) {
			return host + ":" + portStr
		}
		return ""
	}
	if validHost(s) {
		return s
	}
	return ""
}

// IsValidShellNoProxyHost accepts RFC 1123 hostnames and leading-dot domain suffixes (`.domain`).
func IsValidShellNoProxyHost(s string) bool {
	if s == "" || s == "." {
		return false
	}
	if strings.HasPrefix(s, ".") {
		return IsValidHostname(s[1:])
	}
	return IsValidHostname(s)
}

// ExpandShorthandIPv4CIDR converts macOS shorthand IPv4 CIDRs such as `192.0.2/24` into `192.0.2.0/24`.
func ExpandShorthandIPv4CIDR(raw string) (string, bool) {
	host, maskStr, ok := strings.Cut(raw, "/")
	if !ok || host == "" || !IsASCIIUint(maskStr) {
		return "", false
	}
	mask, err := strconv.Atoi(maskStr)
	if err != nil || mask < 0 || mask > 32 {
		return "", false
	}
	parts := strings.Split(host, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return "", false
	}
	octets := make([]string, 0, 4)
	for _, part := range parts {
		if !IsASCIIUint(part) || (len(part) > 1 && part[0] == '0') {
			return "", false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n > 255 {
			return "", false
		}
		octets = append(octets, strconv.Itoa(n))
	}
	for len(octets) < 4 {
		octets = append(octets, "0")
	}
	candidate := strings.Join(octets, ".") + "/" + strconv.Itoa(mask)
	if _, err := netip.ParsePrefix(candidate); err != nil {
		return "", false
	}
	return candidate, true
}

// IsValidNoProxySuffixOrLocalhost accepts only explicit wildcard domain suffixes (`.domain`, converted from `*.domain`)
// and `localhost`; bare domains like `example.org` are rejected so Go's `NO_PROXY` does not widen exact macOS host
// exemptions into wildcard subdomain exemptions.
func IsValidNoProxySuffixOrLocalhost(s string) bool {
	if strings.EqualFold(s, "localhost") {
		return true
	}
	if !strings.HasPrefix(s, ".") || s == "." {
		return false
	}
	return IsValidHostname(s[1:])
}

// IsValidHostname validates an RFC 1123-ish hostname, rejecting numeric-only TLDs and bogus dotted-quad IPs.
func IsValidHostname(host string) bool {
	h := strings.TrimSuffix(host, ".")
	if h == "" || len(h) > 253 {
		return false
	}
	labels := strings.Split(h, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if !IsASCIIAlnum(label[0]) || !IsASCIIAlnum(label[len(label)-1]) {
			return false
		}
		for i := 0; i < len(label); i++ {
			b := label[i]
			if !IsASCIIAlnum(b) && b != '-' {
				return false
			}
		}
	}
	// Reject numeric-only TLDs / bogus dotted-quad IPs (valid IPv4 literals are handled via netip.ParseAddr).
	return !IsASCIIUint(labels[len(labels)-1])
}

// IsValidIPv6Zone validates an IPv6 zone identifier.
func IsValidIPv6Zone(zone string) bool {
	if zone == "" {
		return false
	}
	for i := 0; i < len(zone); i++ {
		b := zone[i]
		if !IsASCIIAlnum(b) && b != '.' && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

// ParseValidPort validates and canonicalizes a TCP port number (1..65535, no leading zero).
func ParseValidPort(s string) (string, bool) {
	if !IsASCIIUint(s) || (len(s) > 1 && s[0] == '0') {
		return "", false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return "", false
	}
	return strconv.Itoa(n), true
}

// IsASCIIUint reports whether s is a non-empty run of ASCII digits.
func IsASCIIUint(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// IsASCIIAlnum reports whether b is an ASCII letter or digit.
func IsASCIIAlnum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// HasUnsafeASCII reports whether s contains any control character, whitespace, or non-ASCII byte.
func HasUnsafeASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b >= 0x7f {
			return true
		}
	}
	return false
}

// ShellProxy holds validated proxy URLs and NO_PROXY lists exported by the user's login shell. The paired fields keep
// the upper- and lower-case spellings distinct until ApplyShellProxyEnv merges them.
type ShellProxy struct {
	HTTPProxy       string
	HTTPProxyLower  string
	HTTPSProxy      string
	HTTPSProxyLower string
	ALLProxy        string
	ALLProxyLower   string
	NoProxy         string
	NoProxyLower    string
}

// HasProxy reports whether any proxy URL is set in either spelling.
func (p ShellProxy) HasProxy() bool {
	return p.HTTPProxy != "" || p.HTTPProxyLower != "" ||
		p.HTTPSProxy != "" || p.HTTPSProxyLower != "" ||
		p.ALLProxy != "" || p.ALLProxyLower != ""
}

func (p ShellProxy) sanitized() ShellProxy {
	return ShellProxy{
		HTTPProxy:       ValidateShellProxyURL(p.HTTPProxy),
		HTTPProxyLower:  ValidateShellProxyURL(p.HTTPProxyLower),
		HTTPSProxy:      ValidateShellProxyURL(p.HTTPSProxy),
		HTTPSProxyLower: ValidateShellProxyURL(p.HTTPSProxyLower),
		ALLProxy:        ValidateShellProxyURL(p.ALLProxy),
		ALLProxyLower:   ValidateShellProxyURL(p.ALLProxyLower),
		NoProxy:         SanitizeShellNoProxy(p.NoProxy),
		NoProxyLower:    SanitizeShellNoProxy(p.NoProxyLower),
	}
}

// ApplyShellProxyEnv merges validated login-shell proxy variables into base without mutating base, syncing uppercase
// and lowercase spellings and keeping loopback addresses excluded via NO_PROXY / no_proxy.
func ApplyShellProxyEnv(base []string, p ShellProxy) []string {
	p = p.sanitized()
	if !p.HasProxy() || HasExplicitProxyEnv(base) {
		return base
	}
	env := slices.Clone(base)
	if upper, lower := cmp.Or(p.HTTPProxy, p.HTTPProxyLower), cmp.Or(p.HTTPProxyLower, p.HTTPProxy); upper != "" {
		env = SetEnvVar(env, "HTTP_PROXY", upper)
		env = SetEnvVar(env, "http_proxy", lower)
	}
	if upper, lower := cmp.Or(p.HTTPSProxy, p.HTTPSProxyLower), cmp.Or(p.HTTPSProxyLower, p.HTTPSProxy); upper != "" {
		env = SetEnvVar(env, "HTTPS_PROXY", upper)
		env = SetEnvVar(env, "https_proxy", lower)
	}
	if upper, lower := cmp.Or(p.ALLProxy, p.ALLProxyLower), cmp.Or(p.ALLProxyLower, p.ALLProxy); upper != "" {
		env = SetEnvVar(env, "ALL_PROXY", upper)
		env = SetEnvVar(env, "all_proxy", lower)
	}
	noProxy := MergeNoProxy(LastEnvValue(env, "NO_PROXY"), LastEnvValue(env, "no_proxy"))
	noProxy = MergeNoProxy(noProxy, LoopbackNoProxy)
	if shellNoProxy := MergeNoProxy(p.NoProxy, p.NoProxyLower); shellNoProxy != "" {
		noProxy = MergeNoProxy(noProxy, shellNoProxy)
	}
	env = SetEnvVar(env, "NO_PROXY", noProxy)
	env = SetEnvVar(env, "no_proxy", noProxy)
	return env
}

// ShellProxyTailBuffer retains at most max bytes from the end of a stream without allocating past max, so noisy rc
// startup output cannot balloon memory while still preserving the trailing framed proxy markers.
type ShellProxyTailBuffer struct {
	max  int
	buf  []byte
	pos  int
	full bool
}

// NewShellProxyTailBuffer creates a tail buffer retaining at most max bytes.
func NewShellProxyTailBuffer(max int) *ShellProxyTailBuffer {
	return &ShellProxyTailBuffer{max: max}
}

func (b *ShellProxyTailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.max <= 0 || n == 0 {
		return n, nil
	}
	if n >= b.max {
		if len(b.buf) != b.max {
			b.buf = make([]byte, b.max)
		}
		copy(b.buf, p[n-b.max:])
		b.pos, b.full = 0, true
		return n, nil
	}
	if !b.full {
		rem := b.max - len(b.buf)
		if n <= rem {
			b.buf = append(b.buf, p...)
			if len(b.buf) == b.max {
				b.pos, b.full = 0, true
			}
			return n, nil
		}
		b.buf = append(b.buf, p[:rem]...)
		b.full = true
		b.pos = 0
		p = p[rem:]
	}
	first := copy(b.buf[b.pos:], p)
	b.pos = (b.pos + first) % b.max
	if first < len(p) {
		second := copy(b.buf[b.pos:], p[first:])
		b.pos = (b.pos + second) % b.max
	}
	return n, nil
}

func (b *ShellProxyTailBuffer) String() string {
	if !b.full {
		return string(b.buf)
	}
	out := make([]byte, b.max)
	first := copy(out, b.buf[b.pos:])
	copy(out[first:], b.buf[:b.pos])
	return string(out)
}

// ParseShellProxyOutput extracts and validates only the eight allowlisted proxy variables from the login-shell probe's
// framed output. Incomplete frames and unknown variable names are ignored.
func ParseShellProxyOutput(out string) ShellProxy {
	i := strings.LastIndex(out, ShellProxyBegin)
	if i < 0 {
		return ShellProxy{}
	}
	body, _, complete := strings.Cut(out[i+len(ShellProxyBegin):], ShellProxyEnd)
	if !complete {
		return ShellProxy{}
	}
	var p ShellProxy
	for _, entry := range strings.Split(body, "\x00") {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		switch k {
		case "HTTP_PROXY":
			p.HTTPProxy = ValidateShellProxyURL(v)
		case "http_proxy":
			p.HTTPProxyLower = ValidateShellProxyURL(v)
		case "HTTPS_PROXY":
			p.HTTPSProxy = ValidateShellProxyURL(v)
		case "https_proxy":
			p.HTTPSProxyLower = ValidateShellProxyURL(v)
		case "ALL_PROXY":
			p.ALLProxy = ValidateShellProxyURL(v)
		case "all_proxy":
			p.ALLProxyLower = ValidateShellProxyURL(v)
		case "NO_PROXY":
			p.NoProxy = SanitizeShellNoProxy(v)
		case "no_proxy":
			p.NoProxyLower = SanitizeShellNoProxy(v)
		}
	}
	return p
}

// ValidateShellProxyURL validates a proxy URL (or bare `host:port`) exported by a shell profile, allowing standard
// HTTP/HTTPS/SOCKS proxy schemes and optional userinfo while rejecting control/whitespace bytes, unsupported schemes,
// invalid hosts/ports, paths (other than `/`), queries, and fragments.
func ValidateShellProxyURL(raw string) string {
	s := strings.Trim(raw, " \t")
	if s == "" || HasUnsafeASCII(s) {
		return ""
	}
	parseTarget := s
	if !strings.Contains(s, "://") {
		host, port, err := net.SplitHostPort(s)
		if err != nil || host == "" || strings.Contains(host, "@") {
			return ""
		}
		if _, ok := ParseValidPort(port); !ok {
			return ""
		}
		parseTarget = "http://" + s
	}
	u, err := url.Parse(parseTarget)
	if err != nil || u.Host == "" || strings.HasSuffix(u.Host, ":") {
		return ""
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "socks", "socks4", "socks4a", "socks5", "socks5h":
	default:
		return ""
	}
	if (u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.Contains(s, "#") {
		return ""
	}
	if port := u.Port(); port != "" {
		if _, ok := ParseValidPort(port); !ok {
			return ""
		}
	}
	host := u.Hostname()
	if host == "" {
		return ""
	}
	bracketed := strings.HasPrefix(u.Host, "[")
	if addr, err := netip.ParseAddr(host); err == nil {
		if bracketed && !addr.Is6() {
			return ""
		}
		if addr.Is6() && addr.Zone() != "" && !IsValidIPv6Zone(addr.Zone()) {
			return ""
		}
	} else if bracketed || !IsValidHostname(host) {
		return ""
	}
	return s
}

// SanitizeShellNoProxy filters a login-shell NO_PROXY / no_proxy list to validated comma-separated host, suffix, IP,
// CIDR, port, or `*` tokens, dropping empty entries and any shell metacharacters, control characters, or malformed items.
func SanitizeShellNoProxy(raw string) string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		norm := NormalizeNoProxyToken(part, true)
		if norm == "" {
			continue
		}
		if norm == "*" {
			return "*"
		}
		low := strings.ToLower(norm)
		if !seen[low] {
			seen[low] = true
			out = append(out, norm)
		}
	}
	return strings.Join(out, ",")
}
