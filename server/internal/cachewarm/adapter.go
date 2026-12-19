package cachewarm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ProviderAdapter owns provider wire formats; Proxy owns cancellation and secrets.
type ProviderAdapter interface {
	Match(method, path string) bool
	replay(body []byte, target string) ([]byte, string, error)
	usage(data []byte, stream bool) (string, tokenUsage, bool)
	settings(body []byte, policy *assistantwire.CacheKeepalive) replaySettings
	session(body []byte) string
}

type tokenUsage struct{ CacheRead, CacheCreation, Output, Prompt int }
type replaySettings struct {
	interval    time.Duration
	minContext  int
	passiveAuth bool
}

// AnthropicAdapter preserves explicit one-hour caching and root-message confirmation.
type AnthropicAdapter struct{}

func (AnthropicAdapter) Match(method, path string) bool {
	return method == http.MethodPost && strings.HasSuffix(path, "/messages")
}
func (AnthropicAdapter) replay(body []byte, target string) ([]byte, string, error) {
	out, _, err := Replay(body)
	return out, target, err
}
func (AnthropicAdapter) session([]byte) string { return "" }
func (AnthropicAdapter) settings(_ []byte, p *assistantwire.CacheKeepalive) replaySettings {
	return replaySettings{interval: time.Duration(p.IntervalMinutes) * time.Minute}
}
func (AnthropicAdapter) usage(data []byte, stream bool) (string, tokenUsage, bool) {
	var event struct {
		Type    string         `json:"type"`
		ID      string         `json:"id"`
		Usage   anthropicUsage `json:"usage"`
		Message struct {
			ID    string         `json:"id"`
			Usage anthropicUsage `json:"usage"`
		} `json:"message"`
	}
	if json.NewDecoder(bytes.NewReader(data)).Decode(&event) != nil {
		return "", tokenUsage{}, false
	}
	if stream {
		if event.Type != "message_start" {
			return "", tokenUsage{}, false
		}
		event.ID, event.Usage = event.Message.ID, event.Message.Usage
	}
	u := event.Usage
	return event.ID, tokenUsage{CacheRead: u.Read, CacheCreation: u.Write, Output: u.Output}, true
}

type anthropicUsage struct {
	Read   int `json:"cache_read_input_tokens"`
	Write  int `json:"cache_creation_input_tokens"`
	Output int `json:"output_tokens"`
}

func (p *Proxy) provider() ProviderAdapter {
	if p.adapter == nil {
		return AnthropicAdapter{}
	}
	return p.adapter
}
