package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/botport"
	"github.com/nwverse/persona/server/internal/rpc"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 12, G: 120, B: 220, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func cardWithVisualPanelAndLink() string {
	hdr := botcard.MetricColumnsRow([]string{"Metric", "Before", "After"}, []int{2, 1, 1}, true)
	row := botcard.MetricColumnsRow([]string{"LCP", "2.4s", "1.1s"}, []int{2, 1, 1}, false)
	return botcard.NewCard("Decision: Ship chart redesign", botcard.Orange, "Decision").
		Markdown("Visual checks passed. Ship the updated chart?").
		Buttons(
			botcard.Btn("Ship now", botcard.Primary, map[string]any{"a": "accept"}),
		).
		Link("Open Preview", "https://preview.example.com/chart").
		PanelElements(
			"View visual evidence & details",
			false,
			botcard.ImageBlock("img_v3_0001_badkey", "Dashboard after"),
			hdr,
			row,
		).
		JSON()
}

func TestFeishuUploadImageBusCall(t *testing.T) {
	needsLarkModule(t)

	var uploadCalls atomic.Int32
	var forcePermErr atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/tenant_access_token/internal"):
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "tok", "expire": 7200})
		case strings.HasSuffix(r.URL.Path, "/im/v1/images"):
			uploadCalls.Add(1)
			if forcePermErr.Load() {
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 99991672, "msg": "missing im:resource permission"})
				return
			}
			mr, err := r.MultipartReader()
			if err != nil {
				t.Errorf("MultipartReader: %v", err)
				http.Error(w, "bad multipart", http.StatusBadRequest)
				return
			}
			var imgType string
			var fileLen int
			for {
				p, err := mr.NextPart()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Errorf("NextPart: %v", err)
					return
				}
				b, _ := io.ReadAll(p)
				switch p.FormName() {
				case "image_type":
					imgType = string(b)
				case "image":
					fileLen = len(b)
				}
			}
			if imgType != "message" || fileLen == 0 {
				t.Errorf("multipart fields: image_type=%q len=%d", imgType, fileLen)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0,
				"data": map[string]any{"image_key": "img_v3_uploaded_ok123"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	h := newTestManager(t)
	h.bots.mu.Lock()
	h.bots.loaded = true
	h.bots.api = botport.New("cli", "sec", srv.URL)
	h.bots.set.Enabled = true
	h.bots.set.Owner = &BotOwner{OpenID: "ou_1", ChatID: "oc_dm"}
	h.bots.mu.Unlock()

	pngBytes := testPNGBytes(t)

	t.Run("valid png returns image_key", func(t *testing.T) {
		params, _ := json.Marshal(map[string]any{"name": "chart.png", "data": pngBytes})
		res, err := h.feishuCall(context.Background(), assistantwire.FeishuUploadImage, params)
		if err != nil {
			t.Fatalf("feishuCall upload_image: %v", err)
		}
		m, _ := res.(map[string]any)
		if m["image_key"] != "img_v3_uploaded_ok123" {
			t.Fatalf("image_key = %v, want img_v3_uploaded_ok123", m["image_key"])
		}
		if got := uploadCalls.Load(); got != 1 {
			t.Fatalf("uploadCalls = %d, want 1", got)
		}
	})

	t.Run("rejects empty, oversize, and non-image bytes before calling API", func(t *testing.T) {
		before := uploadCalls.Load()

		emptyParams, _ := json.Marshal(map[string]any{"name": "empty.png"})
		if _, err := h.feishuCall(context.Background(), assistantwire.FeishuUploadImage, emptyParams); err == nil {
			t.Fatal("expected error for empty data")
		}

		svgParams, _ := json.Marshal(map[string]any{"name": "x.png", "data": []byte("<svg><script>alert(1)</script></svg>")})
		if _, err := h.feishuCall(context.Background(), assistantwire.FeishuUploadImage, svgParams); err == nil {
			t.Fatal("expected error for SVG disguised as PNG")
		}

		big := make([]byte, botcard.MaxUploadImageBytes+1)
		copy(big, pngBytes)
		bigParams, _ := json.Marshal(map[string]any{"name": "big.png", "data": big})
		if _, err := h.feishuCall(context.Background(), assistantwire.FeishuUploadImage, bigParams); !errors.Is(err, botcard.ErrTooLarge) {
			t.Fatalf("oversize err = %v, want ErrTooLarge", err)
		}

		if got := uploadCalls.Load(); got != before {
			t.Fatalf("invalid uploads hit Feishu API %d times, want 0", got-before)
		}
	})

	t.Run("surfaces coded RPC error on Feishu permission denial", func(t *testing.T) {
		forcePermErr.Store(true)
		t.Cleanup(func() { forcePermErr.Store(false) })
		params, _ := json.Marshal(map[string]any{"name": "chart.png", "data": pngBytes})
		_, err := h.feishuCall(context.Background(), assistantwire.FeishuUploadImage, params)
		var rerr *rpc.Error
		if !errors.As(err, &rerr) || rerr.Code != assistantwire.CodeFeishuAPI || !strings.Contains(string(rerr.Data), `"code":99991672`) {
			t.Fatalf("permission err = %v (data=%s), want %s with code 99991672", err, string(rerr.Data), assistantwire.CodeFeishuAPI)
		}
	})
}

func TestBotPostStripsImagesBeforeLinkStripAndFallback(t *testing.T) {
	needsLarkModule(t)

	t.Run("strips rejected img while preserving action buttons, link buttons, and metrics", func(t *testing.T) {
		f := newFakeFallbackAPI(t, func(c fakeFallbackCall) (int, string) {
			if c.msgType == botcard.TypeInteractive && strings.Contains(c.content, `"tag":"img"`) {
				return 230001, "invalid image key"
			}
			return 0, ""
		})
		h := newTestManager(t)
		api := botport.New("cli", "sec", f.srv.URL)
		id, err := h.botPostJSONKeyedOpt(context.Background(), api, "oc_1", "om_p", cardWithVisualPanelAndLink(), "fallback text", "vis-key", false, false)
		if err != nil || id != "om_ok" {
			t.Fatalf("id=%q err=%v", id, err)
		}
		calls := f.snapshot()
		if len(calls) != 2 {
			t.Fatalf("calls = %d, want 2 (card with img, then img-stripped card): %+v", len(calls), calls)
		}
		if calls[0].uuid != "k:vis-key:c" || calls[1].uuid != "k:vis-key:i" {
			t.Fatalf("uuids = [%s, %s], want [k:vis-key:c, k:vis-key:i]", calls[0].uuid, calls[1].uuid)
		}
		if strings.Contains(calls[1].content, `"tag":"img"`) {
			t.Fatalf("second card still contained img element: %s", calls[1].content)
		}
		for _, keep := range []string{`"a":"accept"`, `"open_url"`, `"LCP"`, "Dashboard after"} {
			if !strings.Contains(calls[1].content, keep) {
				t.Errorf("img-stripped card lost %q:\n%s", keep, calls[1].content)
			}
		}
		if err := botcard.ValidateCardNesting(calls[1].content); err != nil {
			t.Fatalf("img-stripped card failed ValidateCardNesting: %v", err)
		}
	})

	t.Run("chains img strip then open_url strip before falling back to rich text", func(t *testing.T) {
		f := newFakeFallbackAPI(t, func(c fakeFallbackCall) (int, string) {
			if c.msgType == botcard.TypeInteractive && (strings.Contains(c.content, `"tag":"img"`) || strings.Contains(c.content, `"open_url"`)) {
				return 99992402, "field validation failed"
			}
			return 0, ""
		})
		h := newTestManager(t)
		api := botport.New("cli", "sec", f.srv.URL)
		id, err := h.botPostJSONKeyedOpt(context.Background(), api, "oc_1", "om_p", cardWithVisualPanelAndLink(), "fallback text", "vis-chain", false, false)
		if err != nil || id != "om_ok" {
			t.Fatalf("id=%q err=%v", id, err)
		}
		calls := f.snapshot()
		if len(calls) != 3 {
			t.Fatalf("calls = %d, want 3 (orig, img-stripped, link-stripped): %+v", len(calls), calls)
		}
		if calls[0].uuid != "k:vis-chain:c" || calls[1].uuid != "k:vis-chain:i" || calls[2].uuid != "k:vis-chain:s" {
			t.Fatalf("uuids = [%s, %s, %s]", calls[0].uuid, calls[1].uuid, calls[2].uuid)
		}
		if strings.Contains(calls[2].content, `"tag":"img"`) || strings.Contains(calls[2].content, `"open_url"`) {
			t.Fatalf("third card still had img or open_url: %s", calls[2].content)
		}
		if !strings.Contains(calls[2].content, `"a":"accept"`) || !strings.Contains(calls[2].content, `"LCP"`) {
			t.Fatalf("third card lost interactive button or metric rows: %s", calls[2].content)
		}
		if err := botcard.ValidateCardNesting(calls[2].content); err != nil {
			t.Fatalf("third card failed ValidateCardNesting: %v", err)
		}
	})
}

func TestFeishuUpdateCardStripsImagesOnRejection(t *testing.T) {
	needsLarkModule(t)

	f := newFakeFallbackAPI(t, func(c fakeFallbackCall) (int, string) {
		if strings.Contains(c.content, `"tag":"img"`) {
			return 230001, "invalid image key"
		}
		return 0, ""
	})
	h := newTestManager(t)
	h.bots.mu.Lock()
	h.bots.loaded = true
	h.bots.api = botport.New("cli", "sec", f.srv.URL)
	h.bots.set.Enabled = true
	h.bots.set.Owner = &BotOwner{OpenID: "ou_1", ChatID: "oc_dm"}
	h.bots.mu.Unlock()

	params, _ := json.Marshal(map[string]any{"message_id": "om_vis", "card": cardWithVisualPanelAndLink()})
	if _, err := h.feishuCall(context.Background(), assistantwire.FeishuUpdateCard, params); err != nil {
		t.Fatalf("FeishuUpdateCard err = %v, want nil after stripping images", err)
	}
	calls := f.snapshot()
	if len(calls) != 2 {
		t.Fatalf("PATCH calls = %d, want 2: %+v", len(calls), calls)
	}
	if strings.Contains(calls[1].content, `"tag":"img"`) || !strings.Contains(calls[1].content, "Dashboard after") || !strings.Contains(calls[1].content, `"LCP"`) {
		t.Fatalf("second PATCH did not strip img cleanly: %s", calls[1].content)
	}
	if err := botcard.ValidateCardNesting(calls[1].content); err != nil {
		t.Fatalf("second PATCH failed ValidateCardNesting: %v", err)
	}
}
