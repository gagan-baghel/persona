package botcard

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/botcard/diagramimage"
)

func seamNum(v float64) *wire.BindableNumber {
	b, _ := json.Marshal(v)
	r := wire.BindableNumber(b)
	return &r
}

func seamExprNum() *wire.BindableNumber {
	r := wire.BindableNumber(json.RawMessage(`{"$expr":["add",1,2]}`))
	return &r
}

func seamDiagram() *wire.Component {
	return &wire.Component{
		Type:    wire.ComponentDiagram,
		Alt:     "seam diagram",
		ViewBox: []float64{0, 0, 100, 60},
		DiagramNodes: []wire.DiagramNode{
			{Kind: wire.DiagramNodeKindRect, X: seamNum(5), Y: seamNum(5), W: seamNum(40), H: seamNum(30)},
			{Kind: wire.DiagramNodeKindLine, X: seamNum(50), Y: seamNum(10), X2: seamNum(95), Y2: seamNum(50)},
		},
	}
}

type fakeDiagramUploader struct {
	key     string
	gotName string
	gotData []byte
	calls   int
	fail    bool
}

func (u *fakeDiagramUploader) UploadImage(_ context.Context, filename string, data []byte) (string, error) {
	u.calls++
	u.gotName = filename
	u.gotData = append(u.gotData, data...)
	if u.fail {
		return "", errors.New("upload boom")
	}
	return u.key, nil
}

func TestDiagramPNGWrapper(t *testing.T) {
	pngBytes, err := DiagramPNG(seamDiagram())
	if err != nil {
		t.Fatalf("DiagramPNG: %v", err)
	}
	if len(pngBytes) < 8 || string(pngBytes[1:4]) != "PNG" {
		t.Fatalf("not a PNG: % x", pngBytes[:min(8, len(pngBytes))])
	}
	if _, err := DiagramPNG(&wire.Component{Type: wire.ComponentText}); err == nil {
		t.Fatal("expected error for non-diagram component")
	}

	// The Options alias keeps the documented literal API usable from another
	// package (FontPath/TargetWidth fields are settable).
	custom, err := diagramimage.RenderPNG(seamDiagram(), diagramimage.Options{TargetWidth: 400})
	if err != nil {
		t.Fatalf("RenderPNG with Options literal: %v", err)
	}
	if len(custom) < 8 || string(custom[1:4]) != "PNG" {
		t.Fatal("custom Options render is not a PNG")
	}
}

func TestFeishuDiagramImageUploader(t *testing.T) {
	const wantKey = "img_v2_rpckey1234567890abcdef"
	var gotMethod, gotName, gotData string
	up := FeishuDiagramImageUploader(func(ctx context.Context, method string, params, out any) error {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > diagramImageUploadTimeout {
			t.Errorf("upload RPC must run under its own bounded timeout, deadline %v (ok=%v)", deadline, ok)
		}
		gotMethod = method
		p := params.(map[string]any)
		gotName, gotData = p["name"].(string), string(p["data"].([]byte))
		if err := json.Unmarshal([]byte(`{"image_key":"`+wantKey+`"}`), out); err != nil {
			t.Errorf("image_key JSON contract: %v", err)
		}
		return nil
	})
	key, err := up.UploadImage(t.Context(), "diagram.png", []byte("PNG-DATA"))
	if err != nil || key != wantKey {
		t.Fatalf("UploadImage = (%q, %v), want %q", key, err, wantKey)
	}
	if gotMethod != "feishu.upload_image" || gotName != "diagram.png" || gotData != "PNG-DATA" {
		t.Fatalf("RPC = (%q, %q, %q)", gotMethod, gotName, gotData)
	}
	if FeishuDiagramImageUploader(nil) != nil {
		t.Fatal("nil RPC transport must produce a nil uploader")
	}
	wantErr := errors.New("RPC unavailable")
	bad := FeishuDiagramImageUploader(func(context.Context, string, any, any) error { return wantErr })
	if _, err := bad.UploadImage(t.Context(), "diagram.png", []byte("PNG-DATA")); !errors.Is(err, wantErr) {
		t.Fatalf("RPC error = %v, want %v", err, wantErr)
	}
}

func TestDiagramImageUploaderForOwnerDM(t *testing.T) {
	up := &fakeDiagramUploader{key: "img_v2_ownerkey1234567890abc"}
	for _, tc := range []struct {
		name string
		ext  map[string]string
		read bool
		want bool
	}{
		{name: "owner DM", ext: map[string]string{}, want: true},
		{name: "read", read: true},
		{name: "group", ext: map[string]string{"chat": "oc_group"}},
		{name: "topic", ext: map[string]string{"thread": "omt_topic"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := DiagramImageUploaderForOwnerDM(up, tc.ext, tc.read)
			if tc.want && got == nil {
				t.Fatal("owner DM lost its uploader")
			}
			if !tc.want && got != nil {
				t.Fatal("non-owner-DM answer received an uploader")
			}
		})
	}
	if DiagramImageUploaderForOwnerDM(nil, map[string]string{}, false) != nil {
		t.Fatal("nil transport must stay nil, not a memo wrapper around nil")
	}
}

func TestDiagramImageMemoizesPerAnswer(t *testing.T) {
	up := &fakeDiagramUploader{key: "img_v2_memokey1234567890abc"}
	memo := DiagramImageUploaderForOwnerDM(up, map[string]string{}, false)
	first, err := DiagramImageElement(context.Background(), seamDiagram(), memo)
	if err != nil || first["img_key"] != up.key {
		t.Fatalf("first render = (%#v, %v)", first, err)
	}
	// A second layout pass re-parses the answer, so it arrives as a new pointer
	// with identical content: no second rasterize+upload, same image key.
	second, err := DiagramImageElement(context.Background(), seamDiagram(), memo)
	if err != nil || second["img_key"] != up.key {
		t.Fatalf("second render = (%#v, %v)", second, err)
	}
	if up.calls != 1 {
		t.Fatalf("uploads = %d, want 1 for two passes over one diagram", up.calls)
	}

	other := seamDiagram()
	other.Alt = "a different diagram"
	if _, err := DiagramImageElement(context.Background(), other, memo); err != nil {
		t.Fatalf("distinct diagram: %v", err)
	}
	if up.calls != 2 {
		t.Fatalf("uploads = %d, want 2 after a distinct diagram", up.calls)
	}

	bad := &fakeDiagramUploader{fail: true}
	failMemo := DiagramImageUploaderForOwnerDM(bad, map[string]string{}, false)
	for i := 0; i < 2; i++ {
		if _, err := DiagramImageElement(context.Background(), seamDiagram(), failMemo); err == nil {
			t.Fatal("upload failure must still fail open")
		}
	}
	if bad.calls != 1 {
		t.Fatalf("failed uploads = %d, want 1 (memoized error)", bad.calls)
	}
}

func TestDiagramImageElementUploads(t *testing.T) {
	up := &fakeDiagramUploader{key: "img_v2_testkey1234567890abc"}
	el, err := DiagramImageElement(context.Background(), seamDiagram(), up)
	if err != nil {
		t.Fatalf("DiagramImageElement: %v", err)
	}
	if el == nil || el["tag"] != "img" {
		t.Fatalf("element = %#v, want img block", el)
	}
	if el["img_key"] != up.key {
		t.Fatalf("img_key = %v", el["img_key"])
	}
	if up.gotName != "diagram.png" {
		t.Fatalf("filename = %q", up.gotName)
	}
	if len(up.gotData) < 8 || string(up.gotData[1:4]) != "PNG" {
		t.Fatal("uploaded bytes are not PNG")
	}

	if _, err := DiagramImageElement(context.Background(), seamDiagram(), nil); !errors.Is(err, ErrDiagramUploadUnavailable) {
		t.Fatalf("nil uploader err = %v, want ErrDiagramUploadUnavailable", err)
	}
	up.fail = true
	if _, err := DiagramImageElement(context.Background(), seamDiagram(), up); err == nil {
		t.Fatal("expected upload failure to propagate")
	}
}

func TestDiagramImageElementRespectsCancelledContext(t *testing.T) {
	// A spent answer send budget must stop the CPU-bound rasterization as well as
	// the upload, so a slow diagram can never crowd out the prose answer.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	up := &fakeDiagramUploader{key: "img_v2_cancelled1234567890abc"}
	if _, err := DiagramImageElement(ctx, seamDiagram(), up); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ctx err = %v, want context.Canceled", err)
	}
	if up.calls != 0 {
		t.Fatalf("cancelled ctx still uploaded %d times", up.calls)
	}
}

func TestViewFeishuDiagramHook(t *testing.T) {
	d := seamDiagram()
	v := &wire.View{Sections: []wire.Section{{Items: []wire.Component{*d}}}}

	// Default: no hook registered -> diagram contributes nothing (prior behavior).
	old := DiagramImageHook
	DiagramImageHook = nil
	t.Cleanup(func() { DiagramImageHook = old })
	if els := ViewFeishuElementsLang(v, "zh-Hans", nil); len(els) != 0 {
		t.Fatalf("default compiler emitted %d elements for diagram, want 0", len(els))
	}

	// Hook wired through the real render+upload helper -> an img element.
	up := &fakeDiagramUploader{key: "img_v2_hookkey1234567890abcd"}
	DiagramImageHook = func(e *wire.Component) (map[string]any, error) {
		return DiagramImageElement(context.Background(), e, up)
	}
	els := ViewFeishuElementsLang(v, "zh-Hans", nil)
	if len(els) != 1 {
		t.Fatalf("elements = %d, want 1: %#v", len(els), els)
	}
	m, ok := els[0].(map[string]any)
	if !ok || m["tag"] != "img" || m["img_key"] != up.key {
		t.Fatalf("element = %#v, want img with key", els[0])
	}

	// Failing hook fails open: diagram omitted, no panic.
	DiagramImageHook = func(*wire.Component) (map[string]any, error) {
		return nil, errors.New("render failed")
	}
	if els := ViewFeishuElementsLang(v, "zh-Hans", nil); len(els) != 0 {
		t.Fatalf("failing hook emitted %d elements, want 0", len(els))
	}
}

func TestViewFeishuDiagramUploaderEntry(t *testing.T) {
	d := seamDiagram()
	v := &wire.View{Sections: []wire.Section{{Items: []wire.Component{*d}}}}
	up := &fakeDiagramUploader{key: "img_v2_ctxkey1234567890abcdef"}

	els := ViewFeishuElementsLangWithDiagramUploader(context.Background(), v, "zh-Hans", up)
	if len(els) != 1 {
		t.Fatalf("elements = %d, want 1: %#v", len(els), els)
	}
	m, ok := els[0].(map[string]any)
	if !ok || m["tag"] != "img" || m["img_key"] != up.key {
		t.Fatalf("element = %#v, want img with key", els[0])
	}
	if len(up.gotData) == 0 || string(up.gotData[1:4]) != "PNG" {
		t.Fatal("uploader did not receive a PNG")
	}

	// Nil uploader degrades to the plain compiler (no hook registered here).
	if els := ViewFeishuElementsLangWithDiagramUploader(context.Background(), v, "zh-Hans", nil); len(els) != 0 {
		t.Fatalf("nil uploader emitted %d elements, want 0", len(els))
	}

	// Upload failure omits the diagram fail-open.
	bad := &fakeDiagramUploader{fail: true}
	if els := ViewFeishuElementsLangWithDiagramUploader(context.Background(), v, "zh-Hans", bad); len(els) != 0 {
		t.Fatalf("failing uploader emitted %d elements, want 0", len(els))
	}
}

func TestDiagramImageElementRejectsInvalidKey(t *testing.T) {
	// An uploader that succeeds but returns an empty/malformed key must yield
	// an explicit error, never (nil, nil) from ImageBlock.
	up := &fakeDiagramUploader{key: ""}
	el, err := DiagramImageElement(context.Background(), seamDiagram(), up)
	if err == nil {
		t.Fatalf("empty key: element=%#v, want error", el)
	}
	if el != nil {
		t.Fatalf("empty key: element=%#v, want nil", el)
	}
}

func TestComponentStaticRejectsExprInsideDiagramNodes(t *testing.T) {
	literal := seamDiagram()
	if !componentStatic(literal) {
		t.Fatal("fully literal diagram must be static")
	}

	// An $expr buried in a node coordinate must make the diagram non-static so
	// the Feishu compiler skips it instead of rasterizing a collapsed image.
	bound := seamDiagram()
	bound.DiagramNodes[0].X = seamExprNum()
	if componentStatic(bound) {
		t.Fatal("diagram with $expr in a node x must not be static")
	}

	// A nested group child binding is caught recursively.
	nested := seamDiagram()
	nested.DiagramNodes = []wire.DiagramNode{{
		Kind: wire.DiagramNodeKindGroup,
		Children: []wire.DiagramNode{{
			Kind: wire.DiagramNodeKindRect, X: seamExprNum(), Y: seamNum(1), W: seamNum(2), H: seamNum(2),
		}},
	}}
	if componentStatic(nested) {
		t.Fatal("nested $expr binding must make the diagram non-static")
	}
}

func TestViewFeishuSkipsExprBoundDiagramBeforeUpload(t *testing.T) {
	bound := seamDiagram()
	bound.DiagramNodes[0].X = seamExprNum()
	v := &wire.View{Sections: []wire.Section{{Items: []wire.Component{*bound}}}}

	up := &fakeDiagramUploader{key: "img_v2_exprkey1234567890ab"}
	els := ViewFeishuElementsLangWithDiagramUploader(context.Background(), v, "zh-Hans", up)
	if len(els) != 0 {
		t.Fatalf("expr-bound diagram emitted %d elements, want 0", len(els))
	}
	if up.gotData != nil {
		t.Fatal("uploader must not be called for a non-static diagram")
	}
}

func TestDiagramImageTotalBudgetFailsOpen(t *testing.T) {
	up := &fakeDiagramUploader{key: "img_v2_budgetkey1234567890ab"}
	memo, ok := DiagramImageUploaderForOwnerDM(up, map[string]string{}, false).(*diagramImageMemo)
	if !ok {
		t.Fatal("owner-DM uploader must be the request-scoped memo")
	}
	memo.deadline = time.Now().Add(-time.Second) // aggregate diagram budget already spent
	el, err := DiagramImageElement(context.Background(), seamDiagram(), memo)
	if err == nil || el != nil {
		t.Fatalf("spent budget = (%#v, %v), want fail-open error", el, err)
	}
	if up.calls != 0 {
		t.Fatalf("spent budget still uploaded %d times", up.calls)
	}
}
