package hubclient

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/i18n"
)

var ErrTransport, ErrResponse = errors.New("hub request failed"), errors.New("invalid hub response")

type (
	HTTPError struct {
		Status       int
		Code, Detail string
		Named        bool
		// Body is the raw error response, kept so callers can distinguish a
		// pre-handler route absence from a handler business error using the
		// strict protocol predicate (sdk/go/ext.PreHandlerRouteAbsent).
		Body   []byte
		Header http.Header
	}
	Client struct {
		base  *url.URL
		token string
		hdr   http.Header
		http  *http.Client
	}
)

func (e *HTTPError) Error() string { return e.Detail }
func ValidID(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsFunc(s, unicode.IsControl)
}
func BaseURL(raw string) (*url.URL, error) {
	if u, err := url.Parse(raw); err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return nil, errors.New("invalid hub URL")
	} else if h := u.Hostname(); u.Scheme == "https" || u.Scheme == "http" && (strings.EqualFold(h, "localhost") || net.ParseIP(h).IsLoopback()) {
		return u, nil
	}
	return nil, errors.New("invalid hub scheme or host")
}
func Token(path, env string) (string, error) {
	const maxTokenBytes = 4096
	var raw string
	if path != "" {
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		b, err := io.ReadAll(io.LimitReader(file, maxTokenBytes+1))
		if err != nil {
			return "", err
		}
		raw = string(b)
	} else if env != "" {
		raw = os.Getenv(env)
	}
	if tok := strings.TrimSpace(raw); len(raw) <= maxTokenBytes && tok != "" && !strings.ContainsFunc(tok, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return tok, nil
	}
	return "", errors.New("invalid token")
}

// Keep one tuned pool for the standard default. A process that installs its own
// round tripper retains control of its connections.
var standardTransport, _ = http.DefaultTransport.(*http.Transport)
var tunedTransport = sync.OnceValue(func() *http.Transport {
	tr := standardTransport.Clone()
	tr.ReadBufferSize, tr.WriteBufferSize, tr.MaxIdleConnsPerHost = 64<<10, 64<<10, 8
	return tr
})

// These describe this CLI's implementation, independent of the serving Hub's policy.
const clientProtocol, minHubProtocol = 2, 1

var cliVersion = "dev"

// SetVersion is called once at startup with the version linked into personad.
func SetVersion(version string) { cliVersion = version }

// Headers declares the same CLI contract on HTTP and WebSocket requests.
func Headers(token string) http.Header {
	return http.Header{
		"Authorization":              {"Bearer " + token},
		"X-Persona-Client":           {"cli/" + cliVersion},
		"X-Persona-Client-Protocol":  {strconv.Itoa(clientProtocol)},
		"X-Persona-Min-Hub-Protocol": {strconv.Itoa(minHubProtocol)},
	}
}

func New(base *url.URL, token string, lang i18n.Lang, timeout time.Duration, features ...string) *Client {
	hdr := Headers(token)
	hdr.Set("Accept-Language", string(lang))
	hdr.Set("Accept", "application/json")
	if s := strings.Join(features, ","); s != "" {
		hdr["X-Persona-Features"] = []string{s}
	}
	hc := &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if tr, ok := http.DefaultTransport.(*http.Transport); ok && tr != nil && tr == standardTransport {
		hc.Transport = tunedTransport()
	}
	return &Client{base: base, token: token, hdr: hdr, http: hc}
}

// WithManager scopes subsequent requests to the manager that supplied the settings.
func (c Client) WithManager(id string) *Client {
	c.hdr = c.hdr.Clone()
	c.hdr.Set(assistantwire.ManagerHeader, id)
	return &c
}

func (c *Client) endpoint(path string, q url.Values) string {
	u := *c.base
	u.RawPath, u.RawQuery = strings.TrimRight(u.EscapedPath(), "/")+path, q.Encode()
	u.Path, _ = url.PathUnescape(u.RawPath)
	return u.String()
}
func readBounded(r io.Reader, contentLen, limit int64) ([]byte, error) {
	if limit < 0 {
		return nil, ErrResponse
	}
	readLimit := limit
	if limit < math.MaxInt64 {
		readLimit++
	}
	var prefix []byte
	if contentLen > 0 && contentLen <= min(limit, 256<<10) {
		prefix = make([]byte, contentLen+1)
		for n := 0; n < len(prefix); {
			read, err := r.Read(prefix[n:])
			n += read
			if err != nil {
				if err == io.EOF && int64(n) >= contentLen && int64(n) <= limit {
					return prefix[:n], nil
				}
				return prefix[:n], ErrResponse
			}
		}
		// A custom transport can underestimate its length. Continue up to
		// the caller's limit, accounting for the bytes already read.
		readLimit -= int64(len(prefix))
	}
	b, err := io.ReadAll(io.LimitReader(r, readLimit))
	if prefix != nil {
		b = append(prefix, b...)
	}
	if err != nil || int64(len(b)) < contentLen || int64(len(b)) > limit {
		return b, ErrResponse
	}
	return b, nil
}
func (c *Client) JSON(ctx context.Context, method, path string, query url.Values, limit int64, out any) (int64, error) {
	_, n, err := c.JSONHeader(ctx, method, path, query, limit, out)
	return n, err
}

// JSONHeader is JSON plus the successful response headers, for protocol markers
// that travel in a header rather than the envelope body.
func (c *Client) JSONHeader(ctx context.Context, method, path string, query url.Values, limit int64, out any) (http.Header, int64, error) {
	resp, body, err := c.exchange(ctx, method, path, query, "", nil, limit)
	if err != nil {
		return nil, int64(len(body)), err
	} else if resp.StatusCode != http.StatusOK {
		return resp.Header, int64(len(body)), c.httpError(resp, body)
	} else if json.Unmarshal(body, out) != nil {
		return resp.Header, int64(len(body)), ErrResponse
	}
	return resp.Header, int64(len(body)), nil
}

// PutJSON sends a single settings change and decodes the server's read-back.
func (c *Client) PutJSON(ctx context.Context, path string, payload []byte, limit int64, out any) error {
	return c.WriteJSON(ctx, http.MethodPut, path, nil, payload, limit, out)
}

// WriteJSON sends one JSON change with routing parameters and decodes the read-back.
func (c *Client) WriteJSON(ctx context.Context, method, path string, query url.Values, payload []byte, limit int64, out any) error {
	resp, body, err := c.exchange(ctx, method, path, query, "", payload, limit)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return c.httpError(resp, body)
	}
	if json.Unmarshal(body, out) != nil {
		return ErrResponse
	}
	return nil
}

func (c *Client) PostOperation(ctx context.Context, path, id string, payload []byte, limit int64) (int, []byte, error) {
	resp, b, err := c.exchange(ctx, http.MethodPost, path, nil, id, payload, limit)
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, b, nil
}
func (c *Client) exchange(ctx context.Context, method, path string, q url.Values, opID string, payload []byte, limit int64) (*http.Response, []byte, error) {
	var in io.Reader
	if payload != nil {
		// A transport must never reopen an operation body for a retry.
		in = io.NopCloser(bytes.NewReader(payload))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path, q), in)
	if err != nil {
		return nil, nil, ErrTransport
	}
	req.Header = c.hdr.Clone()
	if payload != nil {
		req.ContentLength = int64(len(payload))
		req.Header.Set("Content-Type", "application/json")
	}
	if opID != "" {
		req.Header.Set("X-Persona-Op-Id", opID)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, ErrTransport
	}
	defer resp.Body.Close()
	b, err := readBounded(resp.Body, resp.ContentLength, limit)
	return resp, b, err
}
func (c *Client) Hello(ctx context.Context, out any) error {
	cancel := func() {}
	if c.http.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.http.Timeout)
	}
	defer cancel()
	h := c.hdr.Clone()
	h.Del("Accept")
	ws, resp, err := websocket.Dial(ctx, c.endpoint("/api/v1/ws", nil), &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: h})
	if err != nil && resp == nil {
		return ErrTransport
	} else if err != nil {
		var b []byte
		if resp.Body != nil {
			b, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = resp.Body.Close()
		}
		return c.httpError(resp, b)
	}
	defer ws.CloseNow()
	ws.SetReadLimit(1 << 20)
	typ, b, err := ws.Read(ctx)
	if err != nil {
		return ErrTransport
	}
	// A rejection also starts with hello. Do not publish it to the caller or
	// wait for an error frame that an admitted connection will never send.
	var hello struct {
		Protocol  *int `json:"protocol"`
		MinClient int  `json:"min_client_protocol"`
	}
	if typ != websocket.MessageText || json.Unmarshal(b, &hello) != nil {
		return ErrResponse
	}
	lang := i18n.Lang(h.Get("Accept-Language"))
	// The CLI is not a native app: it sends no app build and is not on the
	// iOS/HarmonyOS/Android build-number scales, so min_app_build never gates
	// it. Only the client protocol floor and the hub protocol floor apply.
	if hello.MinClient > clientProtocol {
		return &HTTPError{Status: http.StatusConflict, Code: "app_too_old", Detail: i18n.T(lang, "hub-selfupdate.app_too_old"), Named: true}
	}
	if hello.Protocol != nil && *hello.Protocol < minHubProtocol {
		return &HTTPError{Status: http.StatusConflict, Code: "hub_too_old", Detail: i18n.T(lang, "hub-selfupdate.hub_too_old"), Named: true}
	}
	if json.Unmarshal(b, out) != nil {
		return ErrResponse
	}
	return nil
}
func (c *Client) httpError(resp *http.Response, body []byte) error {
	var w struct{ Code string }
	_, d := json.Unmarshal(body, &w), apierr.Describe(body)
	s := cmp.Or(d, resp.Status)
	if c.token != "" {
		s = strings.ReplaceAll(s, c.token, "[redacted]")
	}
	return &HTTPError{Status: resp.StatusCode, Code: w.Code, Detail: clitext.Inert(s), Named: d != "",
		Body: body, Header: resp.Header.Clone()}
}
