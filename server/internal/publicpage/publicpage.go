package publicpage

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"html"
	"net/http"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	FaviconICOPath   = "/favicon.ico"
	FaviconLightPath = "/favicon-light.png"
	FaviconDarkPath  = "/favicon-dark.png"
)

//go:embed assets/favicon-light.png
var faviconLightPNG []byte

//go:embed assets/favicon-dark.png
var faviconDarkPNG []byte

var (
	faviconICO           []byte
	unavailableStyleHash string
	unavailableCSP       string
	shareViewerCSP       string
)

const unavailableCSS = `:root{--bg:#ffffff;--card:#f5f5f7;--ink:#111113;--ink-2:#505059;--line:#e4e4e9;--sans:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Hiragino Kaku Gothic ProN","Microsoft YaHei","Noto Sans CJK SC","Noto Sans SC","Yu Gothic UI",sans-serif}
@media (prefers-color-scheme:dark){:root{--bg:#111113;--card:#161618;--ink:#f5f5f7;--ink-2:#a3a3ab;--line:#202024}}
*,*::before,*::after{box-sizing:border-box}
html{color-scheme:light dark;background:var(--bg);color:var(--ink);font-family:var(--sans);-webkit-font-smoothing:antialiased;text-rendering:optimizeLegibility}
body{margin:0;min-height:100dvh;display:flex;flex-direction:column;background:var(--bg);color:var(--ink);font-size:1rem;line-height:1.65}
.page{width:100%;max-width:48rem;margin-inline:auto;padding:1.5rem 1.5rem 2.5rem;flex:1 0 auto;display:flex;flex-direction:column;min-width:0}
.card{margin:auto;padding:2rem 1.5rem;max-width:30rem;width:100%;text-align:center;border-radius:.875rem;background:var(--card);border:1px solid var(--line)}
.card h1{margin:0 0 .5rem;font-size:1.125rem;font-weight:600;line-height:1.4;color:var(--ink)}
.card p{margin:0;font-size:.9375rem;line-height:1.65;color:var(--ink-2)}
.footer{margin-top:0;padding-top:1.25rem;border-top:1px solid var(--line);display:flex;align-items:center;justify-content:center;gap:.375rem;font-size:.8125rem;line-height:1.5;color:var(--ink-2);font-weight:550}
.mark{width:1rem;height:1rem;flex-shrink:0;display:block}
@media (max-width:40rem){.page{padding:1.125rem 1rem 2rem}.card{padding:1.75rem 1.25rem}}`

func init() {
	faviconICO = wrapPNGAsICO(faviconLightPNG, 64, 64)
	sum := sha256.Sum256([]byte(unavailableCSS))
	unavailableStyleHash = "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	unavailableCSP = "default-src 'none'; script-src 'none'; style-src " + unavailableStyleHash +
		"; img-src 'self'; font-src 'none'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; worker-src 'none'"
	shareViewerCSP = "default-src 'none'; script-src 'self'; style-src 'self' " + unavailableStyleHash +
		"; connect-src 'self'; img-src 'self'; font-src 'none'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'; worker-src 'none'"
}

func wrapPNGAsICO(png []byte, width, height byte) []byte {
	const headerLen = 6 + 16
	buf := make([]byte, headerLen+len(png))
	binary.LittleEndian.PutUint16(buf[0:2], 0) // reserved
	binary.LittleEndian.PutUint16(buf[2:4], 1) // type: icon
	binary.LittleEndian.PutUint16(buf[4:6], 1) // count: 1 image
	buf[6] = width
	buf[7] = height
	buf[8] = 0                                    // color count
	buf[9] = 0                                    // reserved
	binary.LittleEndian.PutUint16(buf[10:12], 1)  // planes
	binary.LittleEndian.PutUint16(buf[12:14], 32) // bits per pixel
	binary.LittleEndian.PutUint32(buf[14:18], uint32(len(png)))
	binary.LittleEndian.PutUint32(buf[18:22], headerLen)
	copy(buf[headerLen:], png)
	return buf
}

// UnavailableStyleHash returns the quoted CSP sha256 source expression for the unavailable page stylesheet.
func UnavailableStyleHash() string { return unavailableStyleHash }

// UnavailableCSP returns the strict script-free Content-Security-Policy for server-rendered unavailable pages.
func UnavailableCSP() string { return unavailableCSP }

// ShareViewerCSP returns the strict Content-Security-Policy for the public share origin (viewer, favicons, and 404 pages).
func ShareViewerCSP() string { return shareViewerCSP }

// IsFaviconPath reports whether p is one of the static Persona favicon routes served on public origins.
func IsFaviconPath(p string) bool {
	return p == FaviconICOPath || p == FaviconLightPath || p == FaviconDarkPath
}

// ServeFavicon writes the requested embedded Persona favicon if r targets a known favicon route with GET or HEAD.
// It returns true when it wrote the response.
func ServeFavicon(w http.ResponseWriter, r *http.Request) bool {
	if r == nil || r.URL.RawPath != "" || !IsFaviconPath(r.URL.Path) {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	var body []byte
	var contentType string
	switch r.URL.Path {
	case FaviconICOPath:
		body = faviconICO
		contentType = "image/x-icon"
	case FaviconLightPath:
		body = faviconLightPNG
		contentType = "image/png"
	case FaviconDarkPath:
		body = faviconDarkPNG
		contentType = "image/png"
	default:
		return false
	}
	h := w.Header()
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", "public, max-age=3600")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write(body)
	}
	return true
}

// VisitorLang picks the visitor's preferred supported language from Accept-Language, defaulting to English.
func VisitorLang(r *http.Request) i18n.Lang {
	if r == nil {
		return i18n.En
	}
	if lang := i18n.FromRequest(r); lang != "" {
		return lang
	}
	return i18n.En
}

// WantsJSON reports whether the request expects a JSON response rather than a visitor-facing HTML page.
func WantsJSON(r *http.Request, apiPath bool) bool {
	if r == nil || apiPath {
		return true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return true
	}
	accept := strings.TrimSpace(r.Header.Get("Accept"))
	if accept == "" {
		return false
	}
	jsonQ := -1.0
	htmlQ := -1.0
	for part := range strings.SplitSeq(accept, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		media, params, _ := strings.Cut(part, ";")
		media = strings.ToLower(strings.TrimSpace(media))
		q := parseQuality(params)
		if q <= 0 {
			continue
		}
		switch {
		case media == "application/json" || (strings.HasPrefix(media, "application/") && strings.HasSuffix(media, "+json")):
			if q > jsonQ {
				jsonQ = q
			}
		case media == "text/html" || media == "application/xhtml+xml":
			if q > htmlQ {
				htmlQ = q
			}
		}
	}
	return jsonQ > 0 && jsonQ >= htmlQ
}

func parseQuality(params string) float64 {
	if strings.TrimSpace(params) == "" {
		return 1
	}
	for param := range strings.SplitSeq(params, ";") {
		k, v, ok := strings.Cut(param, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(k), "q") {
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil || q < 0 || q > 1 {
				return 0
			}
			return q
		}
	}
	return 1
}

// RenderUnavailableHTML builds the self-contained, localized unavailable page HTML for visitors on public share/publish origins.
func RenderUnavailableHTML(lang i18n.Lang) []byte {
	return renderUnavailableHTML(lang, false)
}

// RenderAppOriginUnavailableHTML builds the localized unavailable page HTML referencing the main web app's icons.
func RenderAppOriginUnavailableHTML(lang i18n.Lang) []byte {
	return renderUnavailableHTML(lang, true)
}

func renderUnavailableHTML(lang i18n.Lang, useAppIcons bool) []byte {
	if lang == "" {
		lang = i18n.En
	}
	brand := i18n.T(lang, "sharing.brand")
	title := i18n.T(lang, "sharing.unavailable_title")
	heading := i18n.T(lang, "sharing.unavailable_heading")
	help := i18n.T(lang, "sharing.unavailable_help")

	lightIcon := FaviconLightPath
	darkIcon := FaviconDarkPath
	icoIcon := FaviconICOPath
	if useAppIcons {
		lightIcon = "/app-icon-64.png"
		darkIcon = "/app-icon-dark-64.png"
		icoIcon = ""
	}

	var b strings.Builder
	b.Grow(2048)
	b.WriteString(`<!doctype html><html lang="`)
	b.WriteString(html.EscapeString(string(lang)))
	b.WriteString(`"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width, initial-scale=1">`)
	b.WriteString(`<meta name="referrer" content="no-referrer"><meta name="robots" content="noindex, noarchive, nofollow">`)
	b.WriteString(`<meta name="color-scheme" content="light dark"><title>`)
	b.WriteString(html.EscapeString(title + " — " + brand))
	b.WriteString(`</title>`)
	b.WriteString(`<link rel="icon" type="image/png" sizes="64x64" href="` + lightIcon + `" media="(prefers-color-scheme: light)">`)
	b.WriteString(`<link rel="icon" type="image/png" sizes="64x64" href="` + darkIcon + `" media="(prefers-color-scheme: dark)">`)
	if icoIcon != "" {
		b.WriteString(`<link rel="icon" href="` + icoIcon + `" sizes="any">`)
	}
	b.WriteString(`<style>`)
	b.WriteString(unavailableCSS)
	b.WriteString(`</style></head><body><main class="page"><section class="card" role="status"><h1>`)
	b.WriteString(html.EscapeString(heading))
	b.WriteString(`</h1><p>`)
	b.WriteString(html.EscapeString(help))
	b.WriteString(`</p></section><footer class="footer"><svg class="mark" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="8" cy="8" r="6"/><circle cx="6" cy="7.2" r="0.7"/><circle cx="10" cy="7.2" r="0.7"/><path d="M6 10c.55.65 1.25 1 2 1s1.45-.35 2-1"/></svg><span>`)
	b.WriteString(html.EscapeString(brand))
	b.WriteString(`</span></footer></main></body></html>`)
	return []byte(b.String())
}

// WriteUnavailableHTML writes the localized unavailable HTML page for public share/publish origins.
func WriteUnavailableHTML(w http.ResponseWriter, r *http.Request, status int) {
	writeUnavailableHTML(w, r, status, false)
}

// WriteAppOriginUnavailableHTML writes the localized unavailable HTML page referencing main app icons.
func WriteAppOriginUnavailableHTML(w http.ResponseWriter, r *http.Request, status int) {
	writeUnavailableHTML(w, r, status, true)
}

func writeUnavailableHTML(w http.ResponseWriter, r *http.Request, status int, useAppIcons bool) {
	lang := VisitorLang(r)
	body := renderUnavailableHTML(lang, useAppIcons)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Vary", "Accept, Accept-Language")
	w.WriteHeader(status)
	if r == nil || r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
