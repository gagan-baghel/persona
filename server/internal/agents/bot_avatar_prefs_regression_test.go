package agents

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/rpc"
)

func TestBotTimeoutMemoAndCancelStatus(t *testing.T) {
	t.Run("rpc_timeout_memoized_and_sanitized", func(t *testing.T) {
		const secret = "/tmp/private-orca.sock token=xyz"
		calls := 0
		caller := BotCallFunc(func(context.Context, string, string, any, any) error {
			calls++
			return &rpc.Error{Code: "timeout", Message: secret}
		})
		src := newTestBot(t, nil, caller)
		svc := NewService(nil, nil, nil, src)
		ctx := context.Background()

		_, err1 := svc.Sessions(ctx, src.Name(), "")
		if err1 == nil {
			t.Fatal("expected timeout error")
		}
		if HTTPStatus(err1) != http.StatusBadGateway {
			t.Fatalf("HTTPStatus = %d, want 502", HTTPStatus(err1))
		}
		if strings.Contains(err1.Error(), secret) || strings.Contains(err1.Error(), "orca.sock") {
			t.Fatalf("error leaked raw details: %q", err1.Error())
		}
		if !errors.Is(err1, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded cause", err1)
		}

		// Second read within timeoutMemo must hit the timeout cache without re-calling the hung bot.
		_, err2 := svc.Sessions(ctx, src.Name(), "")
		if !errors.Is(err2, context.DeadlineExceeded) {
			t.Fatalf("second err = %v, want DeadlineExceeded", err2)
		}
		if calls != 1 {
			t.Fatalf("CallBot called %d times, want 1 (timeout must be memoized)", calls)
		}
	})

	t.Run("deadline_exceeded_memoized", func(t *testing.T) {
		calls := 0
		caller := BotCallFunc(func(context.Context, string, string, any, any) error {
			calls++
			return context.DeadlineExceeded
		})
		src := newTestBot(t, nil, caller)
		svc := NewService(nil, nil, nil, src)
		ctx := context.Background()

		if _, err := svc.Sessions(ctx, src.Name(), ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("first err = %v, want DeadlineExceeded", err)
		}
		if _, err := svc.Sessions(ctx, src.Name(), ""); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("second err = %v, want DeadlineExceeded", err)
		}
		if calls != 1 {
			t.Fatalf("CallBot called %d times, want 1", calls)
		}
	})

	t.Run("source_cancel_does_not_poison_poll_status", func(t *testing.T) {
		caller := BotCallFunc(func(context.Context, string, string, any, any) error {
			return context.Canceled
		})
		src := newTestBot(t, nil, caller)
		svc := NewService(nil, nil, nil, src)
		svc.PollOnce(context.Background())

		if got := svc.listFailure(src.Name()); got != "" {
			t.Fatalf("source-internal cancel poisoned listFailure: %q", got)
		}
		if _, err := src.Sessions(context.Background()); !errors.Is(err, context.Canceled) {
			t.Fatalf("Sessions err = %v, want context.Canceled cause", err)
		}
	})
}

func TestDecodeAvatarCaseXMLSVGAndPalettedICOBounds(t *testing.T) {
	ctx := context.Background()

	var pngBuf bytes.Buffer
	_ = png.Encode(&pngBuf, image.NewNRGBA(image.Rect(0, 0, 2, 2)))

	// Case-insensitive media type and base64 token in data URLs.
	dataURL := "data:IMAGE/PNG; charset=utf-8; BASE64," + base64.StdEncoding.EncodeToString(pngBuf.Bytes())
	a, err := decodeAvatar(ctx, dataURL)
	if err != nil || a.ContentType != "image/png" || !bytes.Equal(a.Data, pngBuf.Bytes()) {
		t.Fatalf("uppercase data URL: avatar=%+v err=%v", a, err)
	}

	// Case-insensitive HTTP Content-Type and XML-prefixed SVG sniffed from octet-stream.
	xmlSVG := "\xef\xbb\xbf<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<!-- avatar -->\n" + svgCircle
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/upper-svg":
			w.Header().Set("Content-Type", "IMAGE/SVG+XML; charset=utf-8")
			_, _ = w.Write([]byte(svgCircle))
		case "/xml-svg":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write([]byte(xmlSVG))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	oldClient := avatarHTTP
	avatarHTTP = srv.Client()
	defer func() { avatarHTTP = oldClient }()

	if a, err := decodeAvatar(ctx, srv.URL+"/upper-svg"); err != nil || a.ContentType != "image/png" {
		t.Fatalf("uppercase SVG content-type: avatar=%+v err=%v", a, err)
	}
	if a, err := decodeAvatar(ctx, srv.URL+"/xml-svg"); err != nil || a.ContentType != "image/png" {
		t.Fatalf("XML-prefixed SVG under octet-stream: avatar=%+v err=%v", a, err)
	}

	// Paletted ICO DIB with biClrUsed = 0x40000001 overflows uint32(14+hdr+colors*4) to 14+hdr+4.
	dib := make([]byte, 40+4+4)
	binary.LittleEndian.PutUint32(dib[0:4], 40)
	binary.LittleEndian.PutUint32(dib[4:8], 1)
	binary.LittleEndian.PutUint32(dib[8:12], 2) // XOR + AND
	binary.LittleEndian.PutUint16(dib[12:14], 1)
	binary.LittleEndian.PutUint16(dib[14:16], 8) // 8-bpp paletted
	binary.LittleEndian.PutUint32(dib[32:36], 0x40000001)
	if _, err := icoToPNG(icoFile(1, 1, dib)); err == nil {
		t.Fatal("accepted paletted ICO with overflowing biClrUsed")
	}

	// Paletted ICO DIB with invalid bpp (16-bpp) must be rejected.
	dib16 := make([]byte, 40+4)
	binary.LittleEndian.PutUint32(dib16[0:4], 40)
	binary.LittleEndian.PutUint32(dib16[4:8], 1)
	binary.LittleEndian.PutUint32(dib16[8:12], 2)
	binary.LittleEndian.PutUint16(dib16[12:14], 1)
	binary.LittleEndian.PutUint16(dib16[14:16], 16)
	if _, err := icoToPNG(icoFile(1, 1, dib16)); err == nil {
		t.Fatal("accepted ICO with unsupported 16-bpp DIB")
	}
}

func TestInMemoryPrefsClonesMutableFields(t *testing.T) {
	ctx := context.Background()
	svc := NewService(nil, nil, nil)

	in := Prefs{
		Pins:     []string{"src:a"},
		View:     View{Providers: []string{"claude"}},
		Sections: []Section{{ID: "sec1", Name: "Work"}},
		Assign:   map[string]string{"src:a": "sec1"},
	}
	saved, err := svc.PutPrefs(ctx, in)
	if err != nil {
		t.Fatalf("PutPrefs: %v", err)
	}

	// Mutating the input and the returned Prefs must not affect stored state.
	in.Pins[0] = "mutated-in"
	in.View.Providers[0] = "mutated-in"
	in.Sections[0].Name = "Mutated In"
	in.Assign["src:a"] = "mutated-in"

	saved.Pins[0] = "mutated-saved"
	saved.View.Providers[0] = "mutated-saved"
	saved.Sections[0].Name = "Mutated Saved"
	saved.Assign["src:a"] = "mutated-saved"

	got, err := svc.Prefs(ctx)
	if err != nil {
		t.Fatalf("Prefs: %v", err)
	}
	if got.Pins[0] != "src:a" || got.View.Providers[0] != "claude" || got.Sections[0].Name != "Work" || got.Assign["src:a"] != "sec1" {
		t.Fatalf("mutations leaked into stored prefs: %+v", got)
	}

	// Mutating the Prefs returned by Get must also not affect subsequent reads.
	got.Pins[0] = "mutated-got"
	got.View.Providers[0] = "mutated-got"
	got.Sections[0].Name = "Mutated Got"
	got.Assign["src:a"] = "mutated-got"

	again, err := svc.Prefs(ctx)
	if err != nil {
		t.Fatalf("Prefs again: %v", err)
	}
	if again.Pins[0] != "src:a" || again.View.Providers[0] != "claude" || again.Sections[0].Name != "Work" || again.Assign["src:a"] != "sec1" {
		t.Fatalf("read mutations leaked into stored prefs: %+v", again)
	}
}
