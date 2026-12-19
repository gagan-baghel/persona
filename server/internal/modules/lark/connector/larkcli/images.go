package larkcli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/connectorwire"
	adapter "github.com/nwverse/persona/server/internal/modules/lark/larkcli"
)

// messageImage accepts the two official CLI projections, structured image_key
// content and the shortcut's [Image: key] text. No remote URL is accepted.
func messageImage(m adapter.Message) []connectorwire.ThreadMedia {
	if m.Deleted || m.MsgType != "image" {
		return nil
	}
	raw := m.Content
	var text string
	if json.Unmarshal(raw, &text) == nil {
		raw = json.RawMessage(text)
	}
	var content struct {
		ImageKey string `json:"image_key"`
		Text     string `json:"text"`
	}
	_ = json.Unmarshal(raw, &content)
	key := content.ImageKey
	if key == "" {
		if content.Text != "" {
			text = content.Text
		}
		text = strings.TrimSpace(text)
		if strings.HasPrefix(text, "[Image: ") && strings.HasSuffix(text, "]") {
			key = text[len("[Image: ") : len(text)-1]
		}
	}
	if !imageID(m.MessageID, "om_") || !imageID(key, "img_") {
		return nil
	}
	return []connectorwire.ThreadMedia{{Kind: "image", Ref: m.MessageID + "/" + key}}
}

func imageID(value, prefix string) bool {
	if !strings.HasPrefix(value, prefix) || len(value) <= len(prefix) || len(value) > 256 {
		return false
	}
	for _, c := range value[len(prefix):] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// Media re-reads the source message before downloading: an arbitrary client key
// cannot borrow a different message's authorization. The host authenticates and
// caches passive media through its existing connector media route.
func (c *Connector) Media(ctx context.Context, ref string) (connectorwire.Media, error) {
	id, key, ok := strings.Cut(ref, "/")
	if !ok || !imageID(id, "om_") || !imageID(key, "img_") {
		return connectorwire.Media{}, errors.New("invalid image reference")
	}
	m, found, err := c.runner.MessageAs(ctx, "user", id)
	if err != nil {
		return connectorwire.Media{}, conversationError(err)
	}
	media := messageImage(m)
	if !found || len(media) != 1 || media[0].Ref != ref {
		return connectorwire.Media{}, errors.New("image no longer available")
	}
	if c.replyMessageExcluded(m) {
		return connectorwire.Media{}, errors.New("image unavailable")
	}
	data, err := c.runner.DownloadImage(ctx, id, key, connectorwire.MediaMost)
	if err != nil {
		return connectorwire.Media{}, conversationError(err)
	}
	mime := http.DetectContentType(data)
	if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" && mime != "image/webp" {
		return connectorwire.Media{}, errors.New("unsupported image")
	}
	return connectorwire.Media{Mime: mime, Data: data}, nil
}
