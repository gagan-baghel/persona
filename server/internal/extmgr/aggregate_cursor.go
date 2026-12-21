package extmgr

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extmgr/aggregatecursor"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/secretkey"
)

// The cross-extension read-only cursor (assistantwire.AggregateCursorPath): an extension's token with agents.read
// reads the registered sources' public changes, and nothing else. The endpoint is off unless
// assistant.aggregate_cursor is on in manager.json, and with no registered source it answers an empty page. The
// cursor is signed with a key derived from the manager's secret.key, so a cursor from another manager or process
// opens nothing.

const (
	aggregateCursorKeyInfo = "persona/extmgr/aggregate-cursor/root/v1"
	aggregateCursorTTL     = 15 * time.Minute
)

// aggregateCursorRoutes registers the cursor handler on the route the hub relays. The manager keeps no sources of
// its own: extensions and the assistant register them at composition time.
func (h *Manager) aggregateCursorRoutes(api *http.ServeMux) {
	if h.secret == nil {
		h.logf("extensions: aggregate cursor needs the manager's secret key")
		return
	}
	key, err := h.secret.Derive(aggregateCursorKeyInfo, secretkey.Size)
	if err != nil {
		h.logf("extensions: aggregate cursor key: %v", err)
		return
	}
	codec, err := aggregatecursor.NewCursorCodec(key, aggregateCursorTTL)
	if err != nil {
		h.logf("extensions: aggregate cursor codec: %v", err)
		return
	}
	handler := aggregatecursor.NewHandler(aggregatecursor.NewRegistry(), codec, h.aggregateCursorEnabled, nil)
	api.Handle(assistantwire.AggregateCursorRoute, handler)
}

// aggregateCursorEnabled reads assistant.aggregate_cursor from the manager's manager.json on each request, so the
// switch takes effect without a restart. A missing file or key is the default, off.
func (h *Manager) aggregateCursorEnabled() bool {
	if h.opts.ConfigFile == "" {
		return assistantwire.AggregateCursorDefaultEnabled
	}
	raw, err := managerconf.Sections(h.opts.ConfigFile, assistantwire.AggregateCursorFlag)
	if err != nil {
		return false
	}
	var cfg struct {
		Assistant struct {
			AggregateCursor bool `json:"aggregate_cursor"`
		} `json:"assistant"`
		Flag bool `json:"assistant.aggregate_cursor"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return false
	}
	return cfg.Assistant.AggregateCursor || cfg.Flag
}
