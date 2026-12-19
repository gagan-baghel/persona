// Package quota is what a launcher's quota looks like (docs/integrations/launchers.md "Quota") and how a quota plugin reaches the
// launcher's gateway without ever seeing its key. Which gateways are read and how is the quota plugins' business
// (docs/extensions/extensions.md "Quota"): a plugin answers quota.query with a Report, asking the hub (quota.http) to send requests in
// which ${launcher_key} stands for the key. Whoever holds the key — the hub for a launcher added in Persona, the
// machine for a ~/.zshrc one — puts it in (Do), only toward the launcher's own gateway, and takes it out of the answer.
package quota

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modelhttp"
)

// Report is one key's quota as the app shows it.
type Report struct {
	Gateway string `json:"gateway"` // the gateway's id (the plugin's contribution)
	// GatewayName is what the app calls it ("" from an older hub: the app shows Gateway).
	GatewayName string `json:"gateway_name,omitempty"`
	KeyName     string `json:"key_name,omitempty"` // the key's billing name at the gateway (not the key)
	// Usage is the key's own use (today / this week / this month).
	Usage []Usage `json:"usage,omitempty"`
	// Budget is a spending cap set on the key itself, nil when none.
	Budget []Window `json:"budget,omitempty"`
	// Pools are what the key draws on (accounts, providers), each with its windows.
	Pools     []Pool    `json:"pools,omitempty"`
	Note      string    `json:"note,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

type Usage struct {
	Label string `json:"label"` // today / this week / this month (in Chinese)
	// Period is what Label covers, for clients that add the numbers up: PeriodDay, PeriodWeek or PeriodMonth, in the
	// user's time zone (quota.query's tz). "" when the extension does not say: then no client takes it for any period.
	Period   string   `json:"period,omitempty"`
	Requests int64    `json:"requests"`
	Tokens   int64    `json:"tokens"`
	CostUSD  *float64 `json:"cost_usd,omitempty"`
}

// The periods a Usage may name.
const (
	PeriodDay   = "day"
	PeriodWeek  = "week"
	PeriodMonth = "month"
)

// Pool is an account or provider the key's requests go to.
type Pool struct {
	Name    string   `json:"name"`
	State   string   `json:"state,omitempty"`  // available | cooldown | exhausted | restricted | unavailable | ok | partial | error | unsupported
	Detail  string   `json:"detail,omitempty"` // why, or the state in words
	Windows []Window `json:"windows,omitempty"`
	// Models are per-model windows that have a limit.
	Models []ModelWindows `json:"models,omitempty"`
}

type ModelWindows struct {
	Model   string   `json:"model"`
	Windows []Window `json:"windows"`
}

// Window is one quota window: how much of it is used, of what, until when.
type Window struct {
	Label string `json:"label"` // 5 hours / weekly / monthly / total budget… (in Chinese)
	// UsedRatio is 0…1 when the limit is known.
	UsedRatio *float64   `json:"used_ratio,omitempty"`
	Used      *float64   `json:"used,omitempty"`
	Limit     *float64   `json:"limit,omitempty"`
	Unit      string     `json:"unit,omitempty"` // percent | tokens | requests | usd | credits
	ResetsAt  *time.Time `json:"resets_at,omitempty"`
	Exhausted bool       `json:"exhausted,omitempty"`
}

// ErrUnsupported: no quota plugin reads this launcher's gateway.
var ErrUnsupported = i18n.Err("quota.unsupported")

// KeyPlaceholder stands for the launcher's key in a plugin's request (its URL, headers or body).
const KeyPlaceholder = "${launcher_key}"

// Limits of what a plugin may send and get back.
const (
	RequestBodyMost  = 1 << 20
	ResponseBodyMost = 4 << 20
)

// Request is an HTTP request a quota plugin asks the hub to send to the launcher's gateway.
type Request struct {
	Method string `json:"method"`
	// URL is absolute (the gateway's own origin) or a path, taken from the gateway's root (its base URL without /v1).
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
}

// Response is what the gateway answered, the key taken out wherever it shows.
type Response struct {
	Status  int                 `json:"status"`
	Headers map[string][]string `json:"headers,omitempty"`
	Body    string              `json:"body,omitempty"`
}

// Root is the gateway's origin and path prefix without a trailing /v1.
func Root(base string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, i18n.Err("quota.bad_gateway", i18n.Args{"base": i18n.Verbatim(fmt.Sprintf("%q", base))})
	}
	escaped := strings.TrimRight(u.EscapedPath(), "/")
	u.Path = strings.TrimRight(u.Path, "/")
	if strings.HasSuffix(escaped, "/v1") {
		escaped = strings.TrimSuffix(escaped, "/v1")
		u.Path = strings.TrimSuffix(u.Path, "/v1")
	}
	u.RawPath = ""
	if escaped != (&url.URL{Path: u.Path}).EscapedPath() {
		u.RawPath = escaped
	}
	u.RawQuery, u.Fragment, u.User = "", "", nil
	return u, nil
}

// Target is where a plugin's request goes: an absolute URL of the gateway's own origin, or a path under its root.
// Anything else is refused, so the key goes nowhere it did not already go.
func Target(base, raw string) (*url.URL, error) {
	root, err := Root(base)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
		u, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		out := *root
		escaped := strings.TrimRight(root.EscapedPath(), "/") + u.EscapedPath()
		out.Path = strings.TrimRight(root.Path, "/") + u.Path
		out.RawPath = ""
		if escaped != (&url.URL{Path: out.Path}).EscapedPath() {
			out.RawPath = escaped
		}
		out.RawQuery = u.RawQuery
		return &out, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != root.Scheme || !strings.EqualFold(u.Host, root.Host) || u.User != nil {
		return nil, i18n.Err("quota.other_origin", i18n.Args{"origin": i18n.Verbatim(root.Scheme + "://" + root.Host)})
	}
	u.Fragment = ""
	return u, nil
}

var methods = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead}

// Do sends a plugin's request to the gateway behind base with key put in for KeyPlaceholder, and answers with the key
// taken out of the response. Redirects are followed only within the gateway's origin.
func Do(ctx context.Context, client *http.Client, base, key string, r Request) (Response, error) {
	method := strings.ToUpper(r.Method)
	if method == "" {
		method = http.MethodGet
	}
	if !slices.Contains(methods, method) {
		return Response{}, i18n.Err("quota.bad_method", i18n.Args{"method": i18n.Verbatim(r.Method)})
	}
	put := func(s string) string { return strings.ReplaceAll(s, KeyPlaceholder, key) }
	expandedBody := ""
	if len(r.Body) <= RequestBodyMost && r.Body != "" {
		expandedBody = put(r.Body)
	}
	if len(r.Body) > RequestBodyMost || len(expandedBody) > RequestBodyMost {
		return Response{}, i18n.Err("quota.request_too_large")
	}
	target, err := Target(base, r.URL)
	if err != nil {
		return Response{}, err
	}
	// The path carries the key as one escaped segment: a key with "/" or "?" must not add segments or a query.
	replacePathKey(target, key)
	q := target.Query()
	for k, vs := range q {
		for i := range vs {
			vs[i] = put(vs[i])
		}
		q[k] = vs
	}
	target.RawQuery = q.Encode()
	var body io.Reader
	if expandedBody != "" {
		body = strings.NewReader(expandedBody)
	}
	req, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return Response{}, err
	}
	for k, v := range r.Headers {
		if ignoredRequestHeader(k) {
			continue
		}
		req.Header.Set(k, put(v))
	}
	modelhttp.SetDefaultUserAgent(req.Header)
	// A quota or usage read for an extension is Persona's own background request, never an Agent's: its source says so,
	// replacing any source header the extension passed.
	modelhttp.Source{Role: "background"}.ApplyForURL(req.Header, target.String())
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second}
	}
	c := *client
	origin := target.Scheme + "://" + strings.ToLower(target.Host)
	c.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if next.URL.Scheme+"://"+strings.ToLower(next.URL.Host) != origin || next.URL.User != nil {
			return i18n.Err("quota.redirect_elsewhere")
		}
		if len(via) >= 5 {
			return i18n.Err("quota.too_many_redirects")
		}
		return nil
	}
	resp, err := c.Do(req)
	if err != nil {
		return Response{}, errors.New(takeKey(err.Error(), key))
	}
	defer resp.Body.Close()
	data, decompressed, err := readResponseBody(resp, key)
	if err != nil {
		return Response{}, err
	}
	out := Response{Status: resp.StatusCode, Headers: map[string][]string{}}
	for k, vs := range resp.Header {
		if decompressed && (strings.EqualFold(k, "Content-Encoding") || strings.EqualFold(k, "Content-Length")) {
			continue
		}
		for _, v := range vs {
			out.Headers[k] = append(out.Headers[k], takeKey(v, key))
		}
	}
	out.Body = takeKey(string(data), key)
	return out, nil
}

// ignoredRequestHeader reports plugin-supplied headers that must not be forwarded because they override routing
// (Host), disable transparent gzip decoding or negotiate uninspectable encodings (Accept-Encoding), or allow
// partial-response slicing around key redaction (Range / If-Range).
func ignoredRequestHeader(name string) bool {
	return strings.EqualFold(name, "host") ||
		strings.EqualFold(name, "accept-encoding") ||
		strings.EqualFold(name, "range") ||
		strings.EqualFold(name, "if-range")
}

func responseEncodings(h http.Header) []string {
	var out []string
	for _, raw := range h.Values("Content-Encoding") {
		for _, part := range strings.Split(raw, ",") {
			enc := strings.ToLower(strings.TrimSpace(part))
			if enc == "" || enc == "identity" {
				continue
			}
			out = append(out, enc)
		}
	}
	return out
}

func readResponseBody(resp *http.Response, key string) ([]byte, bool, error) {
	encodings := responseEncodings(resp.Header)
	if len(encodings) == 1 && (encodings[0] == "gzip" || encodings[0] == "x-gzip") {
		var first [1]byte
		n, err := io.ReadFull(resp.Body, first[:])
		if n == 0 && err == io.EOF {
			return nil, true, nil
		}
		if err != nil {
			return nil, false, errors.New(takeKey(err.Error(), key))
		}
		src := io.MultiReader(bytes.NewReader(first[:n]), resp.Body)
		gz, err := gzip.NewReader(io.LimitReader(src, ResponseBodyMost+(1<<20)))
		if err != nil {
			return nil, false, errors.New(takeKey(err.Error(), key))
		}
		defer gz.Close()
		data, err := io.ReadAll(io.LimitReader(gz, ResponseBodyMost+1))
		if err != nil {
			return nil, false, errors.New(takeKey(err.Error(), key))
		}
		if len(data) > ResponseBodyMost {
			return nil, false, i18n.Err("quota.response_too_large")
		}
		return data, true, nil
	}
	if len(encodings) > 0 && key != "" {
		return nil, false, errors.New(takeKey(fmt.Sprintf("unsupported response content-encoding %q", strings.Join(encodings, ", ")), key))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, ResponseBodyMost+1))
	if err != nil {
		return nil, false, errors.New(takeKey(err.Error(), key))
	}
	if len(data) > ResponseBodyMost {
		return nil, false, i18n.Err("quota.response_too_large")
	}
	return data, false, nil
}

// replacePathKey substitutes KeyPlaceholder in each path segment of u with key escaped as part of that segment,
// preserving existing escaped segments (such as %2F) and handling any percent-encoding of the placeholder itself.
func replacePathKey(u *url.URL, key string) {
	if !strings.Contains(u.Path, KeyPlaceholder) {
		return
	}
	segs := strings.Split(u.EscapedPath(), "/")
	for i, seg := range segs {
		decoded, err := url.PathUnescape(seg)
		if err != nil || !strings.Contains(decoded, KeyPlaceholder) {
			continue
		}
		segs[i] = url.PathEscape(strings.ReplaceAll(decoded, KeyPlaceholder, key))
	}
	escaped := strings.Join(segs, "/")
	u.Path = strings.ReplaceAll(u.Path, KeyPlaceholder, key)
	u.RawPath = ""
	if escaped != (&url.URL{Path: u.Path}).EscapedPath() {
		u.RawPath = escaped
	}
}

// takeKey replaces key in s with KeyPlaceholder, as written, URL-escaped, or JSON-escaped: a key in the query of a
// request that failed or echoed in JSON shows up escaped.
func takeKey(s, key string) string {
	if key == "" {
		return s
	}
	forms := []string{url.QueryEscape(key), url.PathEscape(key)}
	if jb, err := json.Marshal(key); err == nil && len(jb) >= 2 {
		je := string(jb[1 : len(jb)-1])
		forms = append(forms, strings.ReplaceAll(je, "/", `\/`), je)
	}
	forms = append(forms, strings.ReplaceAll(key, "/", `\/`), key)
	for _, form := range forms {
		if form != "" {
			s = strings.ReplaceAll(s, form, KeyPlaceholder)
		}
	}
	return s
}

const _ = "未本地化中文字符串测试"
