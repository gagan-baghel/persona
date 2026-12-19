package netproxy

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/http/httpproxy"
)

// ChannelProxyFunc builds the proxy selection for an execution channel's direct outbound calls, such as model
// discovery. A channel's own proxy is deployment routing stored with the channel and is projected to remote nodes, so
// when the channel sets one it wins over the process environment and its NoProxy bypass list applies. When the channel
// has no proxy of its own, the hub process's proxy environment is the deployment's routing and is followed with the
// same rules and read timing as EnvHTTPClient: the environment is read when the selector is built, upper-case names
// win, the CGI HTTP_PROXY refusal applies, and NO_PROXY is honored together with any channel NoProxy bypass list.
//
// The returned function is the shape of http.Transport.Proxy. A non-empty channelProxy keeps the acceptance the
// discovery code had before this helper existed: it must parse as a URL with a host. A malformed value is an error;
// callers map it to their own generic failure so no proxy address or parse detail leaves the manager.
func ChannelProxyFunc(channelProxy, noProxy string) (func(*http.Request) (*url.URL, error), error) {
	channelProxy = strings.TrimSpace(channelProxy)
	noProxy = strings.TrimSpace(noProxy)
	if channelProxy == "" {
		cfg := envProxyConfig()
		cfg.NoProxy = mergeNoProxy(cfg.NoProxy, noProxy)
		use := cfg.ProxyFunc()
		return func(r *http.Request) (*url.URL, error) { return use(r.URL) }, nil
	}
	u, err := url.Parse(channelProxy)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid channel proxy %q", redact(channelProxy))
	}
	use := (&httpproxy.Config{HTTPProxy: u.String(), HTTPSProxy: u.String(), NoProxy: noProxy}).ProxyFunc()
	return func(r *http.Request) (*url.URL, error) { return use(r.URL) }, nil
}

// mergeNoProxy combines an inherited NO_PROXY list with an additional bypass list while preserving "*" wildcards.
func mergeNoProxy(base, extra string) string {
	base = strings.TrimSpace(base)
	extra = strings.TrimSpace(extra)
	switch {
	case extra == "":
		return base
	case base == "":
		return extra
	case base == "*" || extra == "*":
		return "*"
	default:
		return base + "," + extra
	}
}

// ChannelTransport clones the default transport with ChannelProxyFunc installed. The clone keeps the default
// transport's dial, TLS and timeout-adjacent settings; the caller owns the transport and closes its idle connections
// after the one-off request.
func ChannelTransport(channelProxy, noProxy string) (*http.Transport, error) {
	proxyFor, err := ChannelProxyFunc(channelProxy, noProxy)
	if err != nil {
		return nil, err
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = proxyFor
	return t, nil
}
