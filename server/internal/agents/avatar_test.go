package agents

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const svgCircle = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><path d="M50 8a42 42 0 1 1 0 84a42 42 0 0 1 0-84z" fill="#FF309B"/></svg>`

func TestAvatarMergedFromFeedAndRasterized(t *testing.T) {
	svgURL := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svgCircle))
	f := &fakeBridge{
		sessions: []AgentSession{{SessionKey: "agent:grok_bot:a:1"}, {SessionKey: "agent:grok_bot:a:2"}},
		avatars:  map[string]string{"agent:grok_bot:a:1": svgURL},
	}
	s := NewService(nil, nil, nil, testBridge{API: f})
	ctx := context.Background()
	list, err := s.Sessions(ctx, "", "")
	if err != nil || len(list) != 2 {
		t.Fatalf("list %v %v", list, err)
	}
	if !list[0].HasAvatar || len(list[0].AvatarVersion) != 12 || list[1].HasAvatar {
		t.Fatalf("avatar flags %+v %+v", list[0], list[1])
	}
	b, _ := json.Marshal(list[0])
	if bytes.Contains(b, []byte("data:")) || !bytes.Contains(b, []byte(`"hasAvatar":true`)) {
		t.Fatalf("list JSON leaks the URL or lacks the flag: %s", b)
	}
	a, err := s.Avatar(ctx, list[0].ID)
	if err != nil || a.ContentType != "image/png" || a.Version != list[0].AvatarVersion {
		t.Fatalf("avatar %v %v", a, err)
	}
	img, err := png.Decode(bytes.NewReader(a.Data))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, al := img.At(64, 64).RGBA(); al == 0 || r>>8 != 0xFF {
		t.Fatalf("center pixel not the fill: r=%x a=%x", r>>8, al>>8)
	}
	if _, _, _, al := img.At(1, 1).RGBA(); al != 0 {
		t.Fatalf("corner should be transparent")
	}
	if _, err := s.Avatar(ctx, list[1].ID); HTTPStatus(err) != http.StatusNotFound {
		t.Fatalf("no avatar: %v", err)
	}
}

func TestDecodeAvatarJPEGDataURL(t *testing.T) {
	a, err := decodeAvatar(context.Background(), "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte{0xff, 0xd8, 0xff, 0xe0}))
	if err != nil || a.ContentType != "image/jpeg" || len(a.Data) != 4 {
		t.Fatalf("%v %v", a, err)
	}
	if _, err := decodeAvatar(context.Background(), "http://insecure/x.png"); err == nil {
		t.Fatal("plain http accepted")
	}
}

// icoFile builds an .ico with one frame of the given bytes (w×h as the directory states it).
func icoFile(w, h byte, frame []byte) []byte {
	b := []byte{0, 0, 1, 0, 1, 0, w, h, 0, 0, 1, 0, 32, 0}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(frame)))
	b = binary.LittleEndian.AppendUint32(b, 22)
	return append(b, frame...)
}

// dib32 is a 2×2 32-bit DIB frame: top-left red opaque, the rest transparent, with an AND mask.
func dib32() []byte {
	h := make([]byte, 40)
	binary.LittleEndian.PutUint32(h[0:4], 40)
	binary.LittleEndian.PutUint32(h[4:8], 2)
	binary.LittleEndian.PutUint32(h[8:12], 4) // XOR + AND
	binary.LittleEndian.PutUint16(h[12:14], 1)
	binary.LittleEndian.PutUint16(h[14:16], 32)
	// bottom-up rows of BGRA: bottom row transparent, top row red then transparent
	px := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xFF, 0xFF, 0, 0, 0, 0}
	mask := make([]byte, 8)
	return append(append(h, px...), mask...)
}

// .ico favicons (a web-backed agent's usual avatar) reach every client as PNG: a PNG frame as it is, a DIB frame
// decoded with its alpha; a broken one is refused rather than served as an image no client can draw.
func TestDecodeAvatarICO(t *testing.T) {
	ctx := context.Background()
	a, err := decodeAvatar(ctx, "data:image/x-icon;base64,"+base64.StdEncoding.EncodeToString(icoFile(2, 2, dib32())))
	if err != nil || a.ContentType != "image/png" {
		t.Fatalf("DIB ico: %v %v", a, err)
	}
	img, err := png.Decode(bytes.NewReader(a.Data))
	if err != nil || img.Bounds().Dx() != 2 || img.Bounds().Dy() != 2 {
		t.Fatalf("decoded %v %v", img, err)
	}
	if r, _, _, al := img.At(0, 0).RGBA(); r>>8 != 0xFF || al>>8 != 0xFF {
		t.Fatalf("top-left should be opaque red: r=%x a=%x", r>>8, al>>8)
	}
	if _, _, _, al := img.At(1, 1).RGBA(); al != 0 {
		t.Fatal("bottom-right should be transparent")
	}

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 3, 3)))
	a, err = decodeAvatar(ctx, "data:image/vnd.microsoft.icon;base64,"+base64.StdEncoding.EncodeToString(icoFile(3, 3, pngBuf.Bytes())))
	if err != nil || a.ContentType != "image/png" || !bytes.Equal(a.Data, pngBuf.Bytes()) {
		t.Fatalf("PNG frame passes through: %v %v", a, err)
	}

	// sniffed by its header even when the type says nothing useful
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(icoFile(2, 2, dib32()))
	}))
	defer srv.Close()
	old := avatarHTTP
	avatarHTTP = srv.Client()
	defer func() { avatarHTTP = old }()
	if a, err := decodeAvatar(ctx, srv.URL+"/favicon.ico"); err != nil || a.ContentType != "image/png" {
		t.Fatalf("fetched ico: %v %v", a, err)
	}

	if _, err := decodeAvatar(ctx, "data:image/x-icon;base64,"+base64.StdEncoding.EncodeToString([]byte{0, 0, 1, 0, 1, 0, 9})); err == nil {
		t.Fatal("a truncated ico was accepted")
	}
}

type accountAvatarSource struct {
	testBridge
	accounts []AgentAccount
}

func (s accountAvatarSource) Status(context.Context) (Status, error) {
	return Status{Source: testSource, Enabled: true, Accounts: s.accounts}, nil
}

func TestAccountAvatarProxiedAndHidesRawURL(t *testing.T) {
	svgURL := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svgCircle))
	acct := WithAccountAvatar(AgentAccount{AccountID: "a1", Provider: "grok_bot", DisplayName: "Grok Bot"}, svgURL)
	if !acct.HasAvatar || len(acct.AvatarVersion) != 12 {
		t.Fatalf("account flags: %+v", acct)
	}
	b, _ := json.Marshal(acct)
	if bytes.Contains(b, []byte("data:")) || !bytes.Contains(b, []byte(`"hasAvatar":true`)) {
		t.Fatalf("account JSON leaks raw URL or lacks flag: %s", b)
	}
	src := accountAvatarSource{
		testBridge: testBridge{API: &fakeBridge{}},
		accounts: []AgentAccount{
			acct,
			{AccountID: "a2", Provider: "grok_bot", DisplayName: "No Avatar"},
		},
	}
	s := NewService(nil, nil, nil, src)
	ctx := context.Background()
	a, err := s.AccountAvatar(ctx, testSource, "a1")
	if err != nil || a.ContentType != "image/png" || a.Version != acct.AvatarVersion {
		t.Fatalf("account avatar: %v %v", a, err)
	}
	if _, err := s.AccountAvatar(ctx, testSource, "a2"); HTTPStatus(err) != http.StatusNotFound {
		t.Fatalf("account without avatar: %v", err)
	}
	if _, err := s.AccountAvatar(ctx, testSource, "missing"); HTTPStatus(err) != http.StatusNotFound {
		t.Fatalf("missing account: %v", err)
	}
	if _, err := s.AccountAvatar(ctx, "unknown", "a1"); HTTPStatus(err) != http.StatusNotFound {
		t.Fatalf("unknown source: %v", err)
	}
}

func TestDecodeAvatarRejectsActiveContentAndSniffsSafeRaster(t *testing.T) {
	ctx := context.Background()

	t.Run("rejects_xhtml_xml_data_url", func(t *testing.T) {
		raw := `data:image/xhtml+xml,<html xmlns="http://www.w3.org/1999/xhtml"><script>alert(1)</script></html>`
		if a, err := decodeAvatar(ctx, raw); err == nil {
			t.Fatalf("expected active image/xhtml+xml data URL to be rejected, got contentType=%q len=%d", a.ContentType, len(a.Data))
		}
	})

	t.Run("rejects_arbitrary_plus_xml_http_response", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/foo+xml")
			_, _ = w.Write([]byte(`<root xmlns="http://www.w3.org/1999/xhtml"><script>alert(1)</script></root>`))
		}))
		defer srv.Close()
		old := avatarHTTP
		avatarHTTP = srv.Client()
		defer func() { avatarHTTP = old }()

		if a, err := decodeAvatar(ctx, srv.URL+"/avatar"); err == nil {
			t.Fatalf("expected active image/foo+xml response to be rejected, got contentType=%q len=%d", a.ContentType, len(a.Data))
		}
	})

	t.Run("rejects_spoofed_png_with_html_payload", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write([]byte(`<html><script>alert(1)</script></html>`))
		}))
		defer srv.Close()
		old := avatarHTTP
		avatarHTTP = srv.Client()
		defer func() { avatarHTTP = old }()

		if a, err := decodeAvatar(ctx, srv.URL+"/avatar.png"); err == nil {
			t.Fatalf("expected spoofed image/png carrying HTML to be rejected, got contentType=%q len=%d", a.ContentType, len(a.Data))
		}
	})

	t.Run("rasterizes_svg_after_many_xml_comments", func(t *testing.T) {
		payload := strings.Repeat("<!-- pad -->", 20) + svgCircle
		raw := "data:image/x-svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(payload))
		a, err := decodeAvatar(ctx, raw)
		if err != nil {
			t.Fatalf("expected SVG after 20 XML comments to rasterize: %v", err)
		}
		if a.ContentType != "image/png" {
			t.Fatalf("contentType = %q, want image/png", a.ContentType)
		}
		if _, err := png.Decode(bytes.NewReader(a.Data)); err != nil {
			t.Fatalf("rasterized avatar is not valid PNG: %v", err)
		}
	})

	t.Run("rasterizes_svg_after_doctype_internal_subset", func(t *testing.T) {
		payload := `<!DOCTYPE svg [<!ENTITY x ">">]>` + svgCircle
		raw := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte(payload))
		a, err := decodeAvatar(ctx, raw)
		if err != nil {
			t.Fatalf("expected SVG after DOCTYPE internal subset to rasterize: %v", err)
		}
		if a.ContentType != "image/png" {
			t.Fatalf("contentType = %q, want image/png", a.ContentType)
		}
		if _, err := png.Decode(bytes.NewReader(a.Data)); err != nil {
			t.Fatalf("rasterized avatar is not valid PNG: %v", err)
		}
	})

	t.Run("normalizes_untrusted_image_header_on_valid_png", func(t *testing.T) {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 2, 2))); err != nil {
			t.Fatalf("encode png: %v", err)
		}
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "image/xhtml+xml")
			_, _ = w.Write(buf.Bytes())
		}))
		defer srv.Close()
		old := avatarHTTP
		avatarHTTP = srv.Client()
		defer func() { avatarHTTP = old }()

		a, err := decodeAvatar(ctx, srv.URL+"/avatar")
		if err != nil {
			t.Fatalf("valid PNG with bogus header failed: %v", err)
		}
		if a.ContentType != "image/png" {
			t.Fatalf("contentType = %q, want sniffed image/png", a.ContentType)
		}
	})
}
