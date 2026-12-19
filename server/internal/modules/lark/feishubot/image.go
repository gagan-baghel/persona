package feishubot

import (
	"context"
	"fmt"
	"net/http"

	"github.com/nwverse/persona/server/extensions/lark/botcodec"
	"github.com/nwverse/persona/server/internal/botcard"
)

// UploadImage uploads a message/card image (PNG, JPEG, WebP, or GIF, <= 5 MiB) to Feishu's
// /open-apis/im/v1/images endpoint and returns its validated image_key for Card JSON 2.0 img
// components. Never trusts file extensions or caller MIME headers; sniffs real magic bytes.
func (c *Client) UploadImage(ctx context.Context, filename string, data []byte) (string, error) {
	if len(data) == 0 {
		return "", &APIError{Op: "upload image", Msg: "image data is empty"}
	}
	if len(data) > botcard.MaxUploadImageBytes {
		return "", fmt.Errorf("%w: exceeds %d MiB", ErrTooLarge, botcard.MaxUploadImageBytes>>20)
	}
	_, ext, ok := botcard.DetectImageMIME(data)
	if !ok {
		return "", &APIError{Op: "upload image", Msg: "unsupported image format (want PNG, JPEG, WebP, or GIF)"}
	}
	body, contentType, err := botcodec.ImageUpload(filename, ext, data)
	if err != nil {
		return "", err
	}
	var out struct {
		Key string `json:"image_key"`
	}
	if err := c.callBody(ctx, "upload image", http.MethodPost, "/open-apis/im/v1/images", body, contentType, &out, false); err != nil {
		return "", err
	}
	if !botcard.ValidImageKey(out.Key) {
		return "", fmt.Errorf("feishu upload image: invalid or empty image_key")
	}
	return out.Key, nil
}
