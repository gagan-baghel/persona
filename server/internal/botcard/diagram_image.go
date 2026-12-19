package botcard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard/diagramimage"
)

// ErrDiagramUploadUnavailable is returned by DiagramImageElement when no
// uploader was supplied; callers should omit the image rather than fail.
var ErrDiagramUploadUnavailable = errors.New("botcard: diagram image uploader unavailable")

// DiagramPNG renders a validated wire diagram component to a deterministic PNG
// (≈1400 px wide, aspect preserved) suitable for Feishu image upload. Feishu
// Card JSON cannot run SVG/JS, so diagram components are rasterized through
// the same allowlisted primitive vocabulary the web client draws.
//
// Font handling: a CJK-capable TTF/OTF is discovered from Options-free
// defaults (DIAGRAMIMAGE_FONT_PATH, the user fonts dir and standard font
// directories). When no font is available the image still contains all
// shapes and text is omitted, so callers always get a valid picture. Use
// diagramimage.RenderPNG directly for explicit Options or ErrNoFont.
func DiagramPNG(e *wire.Component) ([]byte, error) {
	return diagramimage.RenderPNG(e, diagramimage.Options{})
}

// DiagramImageUploader is the upload capability a Feishu send path has. Both
// botport.Bot and modules/lark/feishubot.Client satisfy it with the same
// UploadImage(ctx, filename, png) (image_key, error) signature.
type DiagramImageUploader interface {
	UploadImage(ctx context.Context, filename string, data []byte) (string, error)
}

// diagramImageUploadTimeout bounds one image RPC. The upload runs inside the
// answer's shared send context, so an unbounded (or retrying) Feishu call could
// otherwise consume that whole budget and take the prose answer down with it:
// a slow image must cost only its own element.
const diagramImageUploadTimeout = 10 * time.Second

// diagramImageTotalTimeout bounds all diagram work for one answer, on top of the
// per-RPC diagramImageUploadTimeout: a view may hold many diagrams, and sequential
// 10-second uploads could otherwise eat the answer's shared one-minute send
// context. Past this budget every further diagram fails open to its text fallback,
// leaving most of the send budget for the prose answer itself.
const diagramImageTotalTimeout = 20 * time.Second

// FeishuDiagramImageUploader adapts the send host's existing Feishu RPC transport
// to the request-scoped uploader. The RPC reaches botport.Bot.UploadImage; no
// package-global hook or second Feishu client is involved. ImageBlock validates
// the returned key, preserving DiagramImageElement's fail-open contract.
func FeishuDiagramImageUploader(call func(context.Context, string, any, any) error) DiagramImageUploader {
	if call == nil {
		return nil
	}
	return diagramImageUploaderFunc(func(ctx context.Context, filename string, data []byte) (string, error) {
		var res struct {
			ImageKey string `json:"image_key"`
		}
		ctx, cancel := context.WithTimeout(ctx, diagramImageUploadTimeout)
		defer cancel()
		params := map[string]any{"name": filename, "data": data}
		if err := call(ctx, assistantwire.FeishuUploadImage, params, &res); err != nil {
			return "", err
		}
		return res.ImageKey, nil
	})
}

type diagramImageUploaderFunc func(context.Context, string, []byte) (string, error)

func (f diagramImageUploaderFunc) UploadImage(ctx context.Context, filename string, data []byte) (string, error) {
	return f(ctx, filename, data)
}

// DiagramImageUploaderForOwnerDM limits image upload to the same answer boundary
// as PVactScopeFor: owner DMs, never /read or group/topic runs. The returned
// uploader is request-scoped and memoizes each distinct diagram: one answer is
// laid out more than once (unified-mode probe, final cards, worker fallback), and
// re-rasterizing plus re-uploading the same PNG on every pass would multiply
// Feishu RPC latency and spend a fresh image key each time.
func DiagramImageUploaderForOwnerDM(up DiagramImageUploader, ext map[string]string, read bool) DiagramImageUploader {
	if up == nil || !ownerDMAnswer(ext, read) {
		return nil
	}
	return &diagramImageMemo{up: up, elems: map[string]diagramImageResult{}, deadline: time.Now().Add(diagramImageTotalTimeout)}
}

// FeishuDiagramImageUploaderForOwnerDM is the answer path's constructor: the
// owner-DM gate runs before the RPC closure is allocated, so /read, group and
// topic runs build nothing at all.
func FeishuDiagramImageUploaderForOwnerDM(call func(context.Context, string, any, any) error, ext map[string]string, read bool) DiagramImageUploader {
	if !ownerDMAnswer(ext, read) {
		return nil
	}
	return DiagramImageUploaderForOwnerDM(FeishuDiagramImageUploader(call), ext, read)
}

// diagramImageResult is one memoized render+upload, error included so a failed
// diagram stays fail-open instead of being retried on every layout pass.
type diagramImageResult struct {
	el  map[string]any
	err error
}

// diagramImageMemo caches by the component's canonical JSON: each layout pass
// re-parses the answer, so the same diagram arrives as a fresh pointer.
type diagramImageMemo struct {
	up       DiagramImageUploader
	mu       sync.Mutex
	elems    map[string]diagramImageResult
	deadline time.Time
}

func (m *diagramImageMemo) UploadImage(ctx context.Context, filename string, data []byte) (string, error) {
	return m.up.UploadImage(ctx, filename, data)
}

func (m *diagramImageMemo) element(ctx context.Context, e *wire.Component) (map[string]any, error) {
	raw, err := json.Marshal(e)
	if err != nil {
		return diagramImageElement(ctx, e, m.up)
	}
	m.mu.Lock()
	r, ok := m.elems[string(raw)]
	m.mu.Unlock()
	if ok {
		return cloneDiagramElement(r.el), r.err
	}
	// The per-answer deadline caps aggregate diagram time; once it passes, the
	// derived ctx is already done and diagramImageElement fails open before
	// rasterizing, while memoized hits above stay free.
	ctx, cancel := context.WithDeadline(ctx, m.deadline)
	defer cancel()
	el, err := diagramImageElement(ctx, e, m.up)
	m.mu.Lock()
	m.elems[string(raw)] = diagramImageResult{el: el, err: err}
	m.mu.Unlock()
	return cloneDiagramElement(el), err
}

// cloneDiagramElement keeps layout passes from sharing one mutable element map:
// each card gets its own shallow copy of the flat img block.
func cloneDiagramElement(el map[string]any) map[string]any {
	if el == nil {
		return nil
	}
	out := make(map[string]any, len(el))
	for k, v := range el {
		out[k] = v
	}
	return out
}

// DiagramImageElement renders e, uploads the PNG through up and returns the
// documented Feishu Card 2.0 img element (ImageBlock). It returns an error when
// rendering or upload fails; callers fail open by omitting the diagram rather
// than dropping the whole card.
func DiagramImageElement(ctx context.Context, e *wire.Component, up DiagramImageUploader) (map[string]any, error) {
	if m, ok := up.(*diagramImageMemo); ok {
		return m.element(ctx, e)
	}
	return diagramImageElement(ctx, e, up)
}

func diagramImageElement(ctx context.Context, e *wire.Component, up DiagramImageUploader) (map[string]any, error) {
	if e == nil {
		return nil, diagramimage.ErrInvalidDiagram
	}
	if up == nil {
		return nil, ErrDiagramUploadUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err // no rasterization once the answer's send budget is spent
	}
	pngBytes, err := DiagramPNG(e)
	if err != nil {
		return nil, err
	}
	key, err := up.UploadImage(ctx, "diagram.png", pngBytes)
	if err != nil {
		return nil, err
	}
	el := ImageBlock(key, e.Alt)
	if el == nil {
		// ImageBlock rejects an empty/malformed key. Never return (nil, nil):
		// callers must be able to distinguish "nothing to send" from success.
		return nil, fmt.Errorf("botcard: diagram uploader returned an invalid image key")
	}
	return el, nil
}

// DiagramImageHook is an optional default seam for pure Feishu view compiler
// callers. The real send path passes a request-scoped uploader instead, so
// concurrent answers never share mutable upload state. When both are absent,
// diagram components are omitted. A nil element or non-nil error makes the
// compiler skip that diagram fail-open.
var DiagramImageHook func(e *wire.Component) (map[string]any, error)

// viewDiagramImageElements asks the registered hook for an image element. It
// never panics on a nil/unset hook.
func viewDiagramImageElements(e *wire.Component) []any {
	if DiagramImageHook == nil || e == nil {
		return nil
	}
	el, err := DiagramImageHook(e)
	if err != nil || el == nil {
		return nil
	}
	return []any{el}
}
