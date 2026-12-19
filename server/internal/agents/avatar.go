package agents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/pinneddial"
	"github.com/nwverse/persona/server/internal/remoteimage"
	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
)

// Avatars come from the Lark gateway's feed as data: URLs (Grok Bot's generated one-path SVGs, Muse's JPEGs) or https URLs.
// The list carries only hasAvatar + avatarVersion; GET /api/v1/agents/sessions/{id}/avatar serves the image. SVGs are
// rasterized here to PNG because iOS cannot draw SVG data with public APIs; .ico favicons become PNG too (avatar_ico.go).

const (
	avatarMaxBytes     = 2 << 20
	avatarPixels       = 128
	avatarMaxRedirects = 3
	avatarDialTimeout  = 5 * time.Second
)

// Avatar is a decoded session avatar, ready to serve.
type Avatar struct {
	Data        []byte
	ContentType string
	Version     string
}

func avatarVersion(u string) string {
	sum := sha256.Sum256([]byte(u))
	return hex.EncodeToString(sum[:6])
}

func withAvatar(s Session, avatarURL string) Session {
	if avatarURL == "" {
		return s
	}
	s.AvatarURL, s.HasAvatar, s.AvatarVersion = avatarURL, true, avatarVersion(avatarURL)
	return s
}

// WithAccountAvatar attaches a source-supplied account avatar without exposing its raw URL in JSON.
func WithAccountAvatar(a AgentAccount, avatarURL string) AgentAccount {
	if avatarURL == "" {
		return a
	}
	a.AvatarURL, a.HasAvatar, a.AvatarVersion = avatarURL, true, avatarVersion(avatarURL)
	return a
}

var avatarHTTP = newAvatarHTTPClient()

func newAvatarHTTPClient() *http.Client {
	return newAvatarHTTPClientWith(nil, nil, nil, nil)
}

func newAvatarHTTPClientWith(
	resolve func(context.Context, string) ([]net.IPAddr, error),
	dial pinneddial.ContextDial,
	proxy func(*http.Request) (*url.URL, error),
	tlsCfg *tls.Config,
) *http.Client {
	if resolve == nil {
		resolve = net.DefaultResolver.LookupIPAddr
	}
	if dial == nil {
		dial = (&net.Dialer{Timeout: avatarDialTimeout}).DialContext
	}
	if proxy == nil {
		proxy = http.ProxyFromEnvironment
	}
	return &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: checkAvatarRedirect,
		Transport: &http.Transport{
			Proxy:                  nil, // proxy routing happens after public-IP checks on pinned numeric targets
			DialContext:            dialPublicAvatar(resolve, dial, proxy),
			ForceAttemptHTTP2:      true,
			DisableCompression:     true,
			TLSHandshakeTimeout:    5 * time.Second,
			ResponseHeaderTimeout:  10 * time.Second,
			MaxResponseHeaderBytes: 64 << 10,
			MaxIdleConns:           16,
			MaxIdleConnsPerHost:    2,
			IdleConnTimeout:        30 * time.Second,
			TLSClientConfig:        tlsCfg,
		},
	}
}

func checkAvatarURL(raw string) (*url.URL, error) {
	u, err := remoteimage.CheckURL(raw)
	if err != nil {
		return nil, fmt.Errorf("agents: %w", err)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("agents: unsupported avatar URL")
	}
	return u, nil
}

func checkAvatarRedirect(r *http.Request, via []*http.Request) error {
	if len(via) > avatarMaxRedirects {
		return fmt.Errorf("agents: avatar exceeded %d redirects", avatarMaxRedirects)
	}
	if _, err := checkAvatarURL(r.URL.String()); err != nil {
		return err
	}
	r.Header.Del("Referer")
	return nil
}

func dialPublicAvatar(
	resolve func(context.Context, string) ([]net.IPAddr, error),
	dial pinneddial.ContextDial,
	proxy func(*http.Request) (*url.URL, error),
) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("agents: invalid avatar address")
		}
		var ips []net.IPAddr
		if ip, err := netip.ParseAddr(host); err == nil {
			ips = []net.IPAddr{{IP: net.IP(ip.AsSlice()), Zone: ip.Zone()}}
		} else {
			ips, err = resolve(ctx, host)
			if err != nil {
				return nil, fmt.Errorf("agents: avatar host %s does not resolve: %w", host, err)
			}
		}
		if len(ips) == 0 || len(ips) > 64 {
			return nil, fmt.Errorf("agents: avatar host %s has no usable address", host)
		}
		for _, a := range ips {
			ip, ok := netip.AddrFromSlice(a.IP)
			if !ok || a.Zone != "" || !remoteimage.Public(ip.Unmap()) {
				return nil, fmt.Errorf("agents: avatar host %s is not allowed", host)
			}
		}
		upstream, err := proxy(&http.Request{URL: &url.URL{Scheme: "https", Host: address}})
		if err != nil {
			return nil, fmt.Errorf("agents: avatar proxy: %w", err)
		}
		return pinneddial.Pinned(ctx, network, port, ips, func(ctx context.Context, network, target string) (net.Conn, error) {
			return pinneddial.ThroughProxy(ctx, upstream, network, target, dial)
		})
	}
}

// decodeAvatar turns an avatar URL into image bytes: data: URLs are decoded, https URLs fetched (size-limited), and
// SVG and .ico favicons become PNG.
func decodeAvatar(ctx context.Context, raw string) (*Avatar, error) {
	var data []byte
	var ctype string
	switch {
	case strings.HasPrefix(raw, "data:"):
		meta, payload, ok := strings.Cut(raw[len("data:"):], ",")
		if !ok {
			return nil, fmt.Errorf("agents: malformed data URL")
		}
		parts := strings.Split(meta, ";")
		ctype = strings.ToLower(strings.TrimSpace(parts[0]))
		if strings.EqualFold(strings.TrimSpace(parts[len(parts)-1]), "base64") {
			b, err := base64.StdEncoding.DecodeString(payload)
			if err != nil {
				if b, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "=")); err != nil {
					return nil, fmt.Errorf("agents: avatar base64: %w", err)
				}
			}
			data = b
		} else {
			s, err := url.PathUnescape(payload)
			if err != nil {
				return nil, err
			}
			data = []byte(s)
		}
	case strings.HasPrefix(strings.ToLower(strings.TrimSpace(raw)), "https://"):
		u, err := checkAvatarURL(raw)
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Del("Referer")
		client := avatarHTTP
		if client == nil {
			client = newAvatarHTTPClient()
		} else if client.CheckRedirect == nil {
			cp := *client
			cp.CheckRedirect = checkAvatarRedirect
			client = &cp
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
			return nil, fmt.Errorf("agents: avatar fetch HTTP %d", resp.StatusCode)
		}
		if resp.ContentLength > avatarMaxBytes {
			return nil, fmt.Errorf("agents: avatar too large")
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, avatarMaxBytes+1))
		if err != nil {
			return nil, err
		}
		ctype = strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
		if ctype == "" || ctype == "application/octet-stream" {
			ctype = strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(data), ";")[0]))
		}
	default:
		return nil, fmt.Errorf("agents: unsupported avatar URL")
	}
	if len(data) > avatarMaxBytes {
		return nil, fmt.Errorf("agents: avatar too large")
	}
	if isSVGType(ctype) || looksLikeSVG(data) {
		png, err := rasterizeSVG(data)
		if err != nil {
			return nil, err
		}
		data, ctype = png, "image/png"
	}
	if isICOType(ctype) || looksLikeICO(data) {
		png, err := icoToPNG(data)
		if err != nil {
			return nil, err
		}
		data, ctype = png, "image/png"
	}
	safeType, ok := sniffSafeRasterType(data)
	if !ok {
		return nil, fmt.Errorf("agents: avatar is %q, not a supported raster image", ctype)
	}
	return &Avatar{Data: data, ContentType: safeType, Version: avatarVersion(raw)}, nil
}

func isSVGType(ctype string) bool {
	return ctype == "image/svg+xml" || ctype == "image/svg" || ctype == "image/x-svg+xml"
}

// sniffSafeRasterType identifies a safe, non-executable raster image format from its binary header.
func sniffSafeRasterType(data []byte) (string, bool) {
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png", true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg", true
	case bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a")):
		return "image/gif", true
	case len(data) >= 12 && bytes.Equal(data[:4], []byte("RIFF")) && bytes.Equal(data[8:12], []byte("WEBP")):
		return "image/webp", true
	case len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")):
		switch string(data[8:12]) {
		case "avif", "avis":
			return "image/avif", true
		case "heic", "heix", "hevc", "hevx", "mif1", "msf1":
			return "image/heic", true
		}
	case len(data) >= 18 && data[0] == 'B' && data[1] == 'M':
		dibSize := binary.LittleEndian.Uint32(data[14:18])
		if dibSize == 12 || dibSize == 40 || dibSize == 52 || dibSize == 56 || dibSize == 108 || dibSize == 124 {
			return "image/bmp", true
		}
	}
	return "", false
}

// looksLikeSVG reports whether data starts with an <svg root element, skipping
// any leading UTF-8 BOM, whitespace, XML declaration, comments, or DOCTYPE.
func looksLikeSVG(data []byte) bool {
	b := bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	for len(b) > 0 {
		b = bytes.TrimSpace(b)
		switch {
		case bytes.HasPrefix(b, []byte("<?")):
			i := bytes.Index(b[2:], []byte("?>"))
			if i < 0 {
				return false
			}
			b = b[2+i+2:]
		case bytes.HasPrefix(b, []byte("<!--")):
			i := bytes.Index(b[4:], []byte("-->"))
			if i < 0 {
				return false
			}
			b = b[4+i+3:]
		case len(b) >= len("<!doctype") && strings.EqualFold(string(b[:len("<!doctype")]), "<!doctype"):
			end := skipXMLDoctype(b)
			if end < 0 {
				return false
			}
			b = b[end:]
		default:
			if len(b) < 4 || !strings.EqualFold(string(b[:4]), "<svg") {
				return false
			}
			if len(b) == 4 {
				return true
			}
			next := b[4]
			return next == '>' || next == '/' || next == ' ' || next == '\t' || next == '\r' || next == '\n'
		}
	}
	return false
}

func skipXMLDoctype(b []byte) int {
	i := len("<!doctype")
	subsetDepth := 0
	var quote byte
	for i < len(b) {
		if quote != 0 {
			if b[i] == quote {
				quote = 0
			}
			i++
			continue
		}
		if bytes.HasPrefix(b[i:], []byte("<!--")) {
			end := bytes.Index(b[i+4:], []byte("-->"))
			if end < 0 {
				return -1
			}
			i += 4 + end + 3
			continue
		}
		switch b[i] {
		case '"', '\'':
			quote = b[i]
		case '[':
			subsetDepth++
		case ']':
			if subsetDepth > 0 {
				subsetDepth--
			}
		case '>':
			if subsetDepth == 0 {
				return i + 1
			}
		}
		i++
	}
	return -1
}

func rasterizeSVG(data []byte) (out []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("agents: svg: %v", r)
		}
	}()
	icon, err := oksvg.ReadIconStream(bytes.NewReader(data), oksvg.IgnoreErrorMode)
	if err != nil {
		return nil, err
	}
	icon.SetTarget(0, 0, avatarPixels, avatarPixels)
	img := image.NewRGBA(image.Rect(0, 0, avatarPixels, avatarPixels))
	sc := rasterx.NewScannerGV(avatarPixels, avatarPixels, img, img.Bounds())
	icon.Draw(rasterx.NewDasher(avatarPixels, avatarPixels, sc), 1)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
