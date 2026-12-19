package node

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// Bound concurrent full-image reads and decodes on the node, even when a chat opens many previews at once.
var sessionPreviewSlot = make(chan struct{}, 1)

func (n *Node) handleSessionImage(ctx context.Context, params json.RawMessage) (any, error) {
	const method = "session.image"
	var args map[string]json.RawMessage
	if err := json.Unmarshal(params, &args); err != nil {
		return nil, err
	}
	spec, ok := args["preview"]
	if !ok {
		return n.handleMethod(ctx, method, params)
	}
	var size int
	if err := json.Unmarshal(spec, &size); err != nil || size < 0 || size > proto.ThumbMax {
		return nil, errors.New("invalid image preview size")
	}
	// Runtime peers still receive the original-image request they already implement.
	delete(args, "preview")
	params, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	if size == 0 {
		return n.handleMethod(ctx, method, params)
	}
	ctx, cancel := context.WithTimeout(ctx, thumbTimeout)
	defer cancel()
	select {
	case sessionPreviewSlot <- struct{}{}:
		defer func() { <-sessionPreviewSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// All image sources use the same renderer, including runtime peers that return raw JSON.
	result, err := n.handleMethod(ctx, method, params)
	if err != nil {
		return nil, err
	}
	var source proto.Image
	switch img := result.(type) {
	case *proto.Image:
		if img == nil {
			return nil, errors.New("missing session image")
		}
		source = *img
	case json.RawMessage:
		if err := json.Unmarshal(img, &source); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("invalid session image")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return previewSessionImage(&source, size)
}

func previewSessionImage(source *proto.Image, size int) (*proto.Image, error) {
	noPreview := &rpc.Error{Code: proto.CodeNoThumbnail, Message: "no preview for this image"}
	if source.Data == "" || len(source.Data) > base64.StdEncoding.EncodedLen(thumbMaxSource) {
		return nil, noPreview
	}
	data, err := base64.StdEncoding.DecodeString(source.Data)
	if err != nil || len(data) > thumbMaxSource {
		return nil, noPreview
	}
	r := bytes.NewReader(data)
	cfg, format, err := thumbImageConfig(r)
	if err != nil {
		return nil, noPreview
	}
	preview := &proto.Image{Preview: size, Version: source.ContentVersion()}
	if max(cfg.Width, cfg.Height) <= size {
		preview.Mime, preview.Data = "image/"+format, source.Data
		return preview, nil
	}
	thumb, err := decodeRasterThumb(r, format, size)
	if err != nil {
		return nil, noPreview
	}
	preview.Mime = thumb.Mime
	preview.Data = base64.StdEncoding.EncodeToString(thumb.Data)
	return preview, nil
}
