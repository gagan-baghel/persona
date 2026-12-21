package knowledge

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/knowledgeuihost"
)

// HistoryProvider resolves the verified installation serving this manager.
type HistoryProvider interface {
	Available() bool
	BuiltinInstallation(context.Context, string) (extmgr.Installation, error)
}

// BindHistory attaches the manager before its loops start. Embedders without
// an extension host can inspect the local archive but never schedule a round.
func (c *Component) BindHistory(host HistoryProvider) {
	c.historyHost, c.historyBound = host, true
}

type prepareHistory func(context.Context, json.RawMessage, *[]int) error

func (c *Component) HistoryAvailable(ctx context.Context) bool {
	_, done, _, ok := c.historyRun(ctx)
	if ok {
		done()
	}
	return ok
}

func (c *Component) historyRun(ctx context.Context) (context.Context, context.CancelFunc, prepareHistory, bool) {
	if c.ui == nil || ctx.Err() != nil {
		return nil, nil, nil, false
	}
	if !c.historyBound {
		return ctx, func() {}, nil, true
	}
	h := c.historyHost
	if h == nil || !h.Available() {
		return nil, nil, nil, false
	}
	const id = knowledgeuihost.ModuleID
	slot, err := h.BuiltinInstallation(ctx, id)
	if err != nil {
		return nil, nil, nil, false
	}
	work, done, ok := slot.BindAPI(ctx, id)
	if !ok {
		return nil, nil, nil, false
	}
	prepare := func(ctx context.Context, data json.RawMessage, result *[]int) error {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if _, err := slot.CallJSON(ctx, http.MethodPost, "/prepare", data, "", result); err != nil {
			return err
		}
		current, err := h.BuiltinInstallation(ctx, id)
		if err != nil || !slot.SamePackage(current) || !current.Enabled() {
			return extension.ErrSettingsMoved
		}
		return ctx.Err()
	}
	return work, done, prepare, true
}
