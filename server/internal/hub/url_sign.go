package hub

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/hub/httpauth"
)

// Short-lived, single-resource-scoped signed URLs (`POST /api/v1/auth/url-sign`, query `?sig=v1.<claims>.<mac>`).
//
// Browser elements that cannot send an Authorization header (<img>, <video>, <audio>, <iframe>, streaming downloads,
// and relayed WebSockets) request a short-lived signature scoped strictly to one exact /api/v1/... target path and
// query, bound to the caller's principal and method-restricted to GET/HEAD. Long-lived device tokens never need to
// appear in any URL, DOM attribute, copied link, browser history, or access log.
const (
	urlSignParam        = httpauth.URLSignParam
	urlSignVersion      = httpauth.URLSignVersion
	urlSignDomain       = "persona-url-sign-v1"
	urlSignTTL          = 5 * time.Minute
	urlSignMaxBatch     = 64
	urlSignMaxURLLen    = 4096
	urlSignMaxBody      = 64 << 10
	urlSignCacheFor     = 15 * time.Second
	signedNoStoreHeader = httpauth.SignedNoStoreHeader
	wsAuthSubprotocol   = httpauth.WSAuthSubprotocol
	wsAuthTokenPrefix   = httpauth.WSAuthTokenPrefix
)

func signedURLOf(ctx context.Context) bool { return principalOf(ctx).signed != nil }

// hasSignedDisallowedHeader reports whether a signed request carries a resource-selecting header (such as
// X-Persona-Manager or its legacy alias) that is not covered by the path+query MAC. Signed requests must select a
// manager solely via the MAC-bound query parameter (?manager=).
func hasSignedDisallowedHeader(h http.Header) bool {
	legacyManager := compat.HeaderName(ManagerHeader)
	for k, vals := range h {
		if len(vals) == 0 {
			continue
		}
		if strings.EqualFold(k, ManagerHeader) || strings.EqualFold(k, legacyManager) {
			return true
		}
	}
	return false
}

type urlSignState struct {
	keyOnce      sync.Once
	fallbackKey  []byte
	mu           sync.Mutex
	deviceActive map[string]cachedDeviceActive
}

type cachedDeviceActive struct {
	active bool
	at     time.Time
}

// signedClient travels only with this resource, never with a cached device token.
type signedClient struct {
	Exp            int64 `json:"e"`
	ClientProtocol int   `json:"client_protocol,omitempty"`
	MinHubProtocol int   `json:"min_hub_protocol,omitempty"`
	Build          int   `json:"app_build,omitempty"`
	Web            bool  `json:"web,omitempty"`
}

type signedURLClaims struct {
	signedClient
	ID  string   `json:"d,omitempty"`
	Reg bool     `json:"g,omitempty"`
	R   string   `json:"r"`
	K   string   `json:"k,omitempty"`
	S   []string `json:"s,omitempty"`
	CE  int64    `json:"c,omitempty"`
}

var (
	errURLSignBadRequest = errors.New("invalid target URL for signing")
	errURLSignForbidden  = errors.New("this credential cannot sign the requested URL")
)

func (h *Hub) urlSigningKey() []byte {
	if h.cfg != nil && h.cfg.Token != "" {
		sum := sha256.Sum256([]byte(urlSignDomain + "\x00" + h.cfg.Token))
		return sum[:]
	}
	h.urlSign.keyOnce.Do(func() {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			panic("url_sign: rand.Read failed: " + err.Error())
		}
		h.urlSign.fallbackKey = key
	})
	return h.urlSign.fallbackKey
}

func (h *Hub) invalidateSignedDevice(id string) {
	if id == "" {
		return
	}
	h.urlSign.mu.Lock()
	delete(h.urlSign.deviceActive, id)
	h.urlSign.mu.Unlock()
}

func (h *Hub) isSignedDeviceActive(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return true, nil
	}
	if h.isDeviceRevoked(id) {
		return false, nil
	}
	if h.store == nil {
		return true, nil
	}
	now := time.Now()
	h.urlSign.mu.Lock()
	if c, hit := h.urlSign.deviceActive[id]; hit && now.Sub(c.at) < urlSignCacheFor {
		h.urlSign.mu.Unlock()
		return c.active, nil
	}
	h.urlSign.mu.Unlock()

	tokens, err := h.store.DeviceTokens(ctx)
	if err != nil {
		return false, err
	}
	active := false
	for _, dt := range tokens {
		if dt.ID == id {
			expired := dt.ExpiresAt != nil && !now.Before(*dt.ExpiresAt)
			active = dt.RevokedAt == nil && !expired
			break
		}
	}
	if active && h.isDeviceRevoked(id) {
		active = false
	}
	h.urlSign.mu.Lock()
	if h.urlSign.deviceActive == nil {
		h.urlSign.deviceActive = map[string]cachedDeviceActive{}
	}
	if len(h.urlSign.deviceActive) >= 256 {
		for k, v := range h.urlSign.deviceActive {
			if now.Sub(v.at) >= urlSignCacheFor {
				delete(h.urlSign.deviceActive, k)
			}
		}
		if len(h.urlSign.deviceActive) >= 256 {
			clear(h.urlSign.deviceActive)
		}
	}
	h.urlSign.deviceActive[id] = cachedDeviceActive{active: active, at: now}
	h.urlSign.mu.Unlock()
	return active, nil
}

func validSignedTargetPath(p, rawPath string) bool {
	if !strings.HasPrefix(p, "/api/v1/") {
		return false
	}
	if p == "/api/v1/auth" || strings.HasPrefix(p, "/api/v1/auth/") ||
		p == "/api/v1/admin" || strings.HasPrefix(p, "/api/v1/admin/") {
		return false
	}
	if strings.Contains(p, "//") || strings.ContainsRune(p, '\\') {
		return false
	}
	lowerRaw := strings.ToLower(rawPath)
	if strings.Contains(lowerRaw, "%2f") || strings.Contains(lowerRaw, "%5c") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// canonicalizeSignInput validates a caller-supplied relative /api/v1/... target URL and returns its parsed URL and
// canonical string (escaped path plus deterministically sorted query).
func canonicalizeSignInput(raw string) (*url.URL, string, error) {
	if raw == "" || len(raw) > urlSignMaxURLLen || hasASCIIControl(raw) || strings.ContainsRune(raw, '\\') {
		return nil, "", errURLSignBadRequest
	}
	if !strings.HasPrefix(raw, "/api/v1/") || strings.HasPrefix(raw, "//") {
		return nil, "", errURLSignBadRequest
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" || u.Fragment != "" {
		return nil, "", errURLSignBadRequest
	}
	if !validSignedTargetPath(u.Path, u.RawPath) {
		return nil, "", errURLSignBadRequest
	}
	vals, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, "", errURLSignBadRequest
	}
	if vals.Has("token") || vals.Has(urlSignParam) {
		return nil, "", errURLSignBadRequest
	}
	return u, canonicalTargetString(u.EscapedPath(), vals), nil
}

func canonicalTargetString(escapedPath string, vals url.Values) string {
	if len(vals) == 0 {
		return escapedPath
	}
	return escapedPath + "?" + vals.Encode()
}

func (h *Hub) computeURLSigMAC(payloadB64, canonicalTarget string) []byte {
	mac := hmac.New(sha256.New, h.urlSigningKey())
	mac.Write([]byte(urlSignDomain))
	mac.Write([]byte{'\n'})
	mac.Write([]byte(payloadB64))
	mac.Write([]byte{'\n'})
	mac.Write([]byte(canonicalTarget))
	return mac.Sum(nil)
}

func (h *Hub) canSignTarget(p principal, target *url.URL) bool {
	if p.PairHash != "" {
		return false
	}
	syn := &http.Request{Method: http.MethodGet, URL: target, Header: http.Header{}}
	if h.isWebBundleOwnerRoute(syn) && p.Role != roleFull {
		return false
	}
	switch p.Role {
	case roleFull:
		return true
	case roleReadOnly:
		if !h.readOnlyPrincipalAllowed(p.Kind) || p.ExpiresAt.IsZero() || !time.Now().Before(p.ExpiresAt) {
			return false
		}
		return h.readOnlyAllowsTarget(syn, p)
	case roleScoped:
		scope := h.scopedDeviceRoute(syn)
		return deviceAgentScope(scope) && slices.Contains(p.Scopes, scope)
	case roleAnswer:
		return allowed(p, http.MethodGet, target.Path)
	default:
		return false
	}
}

func (h *Hub) signURLForPrincipal(p principal, client requestClient, raw string, now time.Time) (string, time.Time, error) {
	u, canonical, err := canonicalizeSignInput(raw)
	if err != nil {
		return "", time.Time{}, err
	}
	if !h.canSignTarget(p, u) {
		return "", time.Time{}, errURLSignForbidden
	}
	exp := now.Add(urlSignTTL)
	if !p.ExpiresAt.IsZero() && p.ExpiresAt.Before(exp) {
		exp = p.ExpiresAt
	}
	if p.signed != nil && exp.Unix() > p.signed.Exp {
		exp = time.Unix(p.signed.Exp, 0).UTC()
	}
	if !now.Before(exp) {
		return "", time.Time{}, errURLSignForbidden
	}
	claims := signedURLClaims{ID: p.ID, Reg: p.registeredDevice, R: p.Role, K: p.Kind, S: p.Scopes}
	claims.Exp, claims.Web = exp.Unix(), strings.EqualFold(client.Platform, "web")
	claims.ClientProtocol, claims.MinHubProtocol = client.ClientProtocol, client.MinHubProtocol
	if !claims.Web {
		claims.Build = client.Build
	}
	if !p.ExpiresAt.IsZero() {
		claims.CE = p.ExpiresAt.Unix()
	}
	rawClaims, err := json.Marshal(claims)
	if err != nil {
		return "", time.Time{}, err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(rawClaims)
	macB64 := base64.RawURLEncoding.EncodeToString(h.computeURLSigMAC(payloadB64, canonical))
	sig := urlSignVersion + "." + payloadB64 + "." + macB64
	sep := "?"
	if strings.Contains(raw, "?") {
		sep = "&"
	}
	return raw + sep + urlSignParam + "=" + sig, exp, nil
}

func (h *Hub) verifySignedURL(r *http.Request) (principal, bool, error) {
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || hasSignedDisallowedHeader(r.Header) ||
		!validSignedTargetPath(r.URL.Path, r.URL.RawPath) {
		return principal{}, false, nil
	}
	vals, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return principal{}, false, nil
	}
	sigs := vals[urlSignParam]
	if len(sigs) != 1 || vals.Has("token") {
		return principal{}, false, nil
	}
	parts := strings.Split(sigs[0], ".")
	if len(parts) != 3 || parts[0] != urlSignVersion || parts[1] == "" || parts[2] == "" {
		return principal{}, false, nil
	}
	gotMAC, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return principal{}, false, nil
	}
	vals.Del(urlSignParam)
	canonical := canonicalTargetString(r.URL.EscapedPath(), vals)
	wantMAC := h.computeURLSigMAC(parts[1], canonical)
	if !hmac.Equal(gotMAC, wantMAC) {
		return principal{}, false, nil
	}
	rawClaims, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return principal{}, false, nil
	}
	var claims signedURLClaims
	if err := json.Unmarshal(rawClaims, &claims); err != nil {
		return principal{}, false, nil
	}
	now := time.Now().UTC()
	if now.Unix() >= claims.Exp || claims.CE > 0 && now.Unix() >= claims.CE {
		return principal{}, false, nil
	}
	switch claims.R {
	case roleFull, roleReadOnly, roleScoped, roleAnswer:
	default:
		return principal{}, false, nil
	}
	if claims.R == roleReadOnly && claims.CE == 0 {
		return principal{}, false, nil
	}
	if claims.K == tokenKindViewLink && !h.hasViewLinkID(claims.ID) {
		return principal{}, false, nil
	}
	if claims.Reg && claims.ID != "" {
		active, err := h.isSignedDeviceActive(r.Context(), claims.ID)
		if err != nil {
			return principal{}, false, err
		}
		if !active {
			return principal{}, false, nil
		}
	}
	p := principal{
		signed:           &claims.signedClient,
		ID:               claims.ID,
		Role:             claims.R,
		Kind:             claims.K,
		Scopes:           claims.S,
		registeredDevice: claims.Reg,
	}
	if claims.CE > 0 {
		p.ExpiresAt = time.Unix(claims.CE, 0).UTC()
	}
	return p, true, nil
}

type urlSignRequest struct {
	URLs []string `json:"urls"`
}

type urlSignResponse struct {
	URLs      []string  `json:"urls"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (h *Hub) handleURLSign(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if signedURLOf(r.Context()) {
		writeErrCode(w, http.StatusForbidden, "signed_url_cannot_resign", errors.New("a signed URL cannot mint new signed URLs"))
		return
	}
	p := principalOf(r.Context())
	if p.PairHash != "" || (p.Role != roleFull && p.Role != roleReadOnly && p.Role != roleScoped && p.Role != roleAnswer) {
		writeErrCode(w, http.StatusForbidden, "forbidden", errURLSignForbidden)
		return
	}
	var req urlSignRequest
	if err := decodeJSONBody(w, r, &req, urlSignMaxBody); err != nil {
		writeBodyErr(w, err, err)
		return
	}
	if len(req.URLs) == 0 || len(req.URLs) > urlSignMaxBatch {
		writeErrCode(w, http.StatusBadRequest, "bad_request", errors.New("urls must contain between 1 and 64 entries"))
		return
	}
	now := time.Now().UTC()
	out := make([]string, len(req.URLs))
	var minExp time.Time
	for i, raw := range req.URLs {
		signed, exp, err := h.signURLForPrincipal(p, requestClientOf(r.Context()), raw, now)
		if err != nil {
			if errors.Is(err, errURLSignForbidden) {
				writeErrCode(w, http.StatusForbidden, "forbidden", err)
			} else {
				writeErrCode(w, http.StatusBadRequest, "bad_request", err)
			}
			return
		}
		out[i] = signed
		if minExp.IsZero() || exp.Before(minExp) {
			minExp = exp
		}
	}
	writeJSON(w, urlSignResponse{
		URLs:      out,
		ExpiresAt: minExp.UTC().Truncate(time.Second),
	})
}
