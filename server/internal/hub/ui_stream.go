package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extwire"
)

func (h *Hub) uiPrincipal(c *client) extwire.UIPrincipal {
	principal := cmp.Or(c.device, "owner")
	return extwire.UIPrincipal{Hub: h.hubID(), Principal: principal, Connection: c.uiConnection, Role: c.role, Paired: strings.HasPrefix(c.device, "pair_"), Lang: string(c.lang())}
}

type uiStreamRequest struct {
	who      extwire.UIPrincipal
	envelope wire.UIStreamClientEnvelope
	raw      json.RawMessage
}

// forwardUIStream routes private requests over the existing socket to a manager-owned page.
func (h *Hub) forwardUIStream(ctx context.Context, c *client, raw []byte) {
	if len(raw) > 64<<10 || !c.wants(extwire.FeatureUIStream) || c.role != roleFull || c.uiConnection == "" {
		return
	}
	var envelope wire.UIStreamClientEnvelope
	if json.Unmarshal(raw, &envelope) != nil {
		return
	}
	// One routing worker admits managers in reader order, including an implicit
	// manager whose identity needs a store lookup. Calls themselves run independently.
	if c.uiRoute == nil {
		c.uiRoute = make(chan uiStreamRequest, cap(c.uiRequests))
		c.uiWork.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case request := <-c.uiRoute:
					h.routeUIStream(ctx, c, request)
				}
			}
		})
	}
	select {
	case <-ctx.Done():
	case c.uiRoute <- uiStreamRequest{h.uiPrincipal(c), envelope, raw}:
	}
}

func (h *Hub) routeUIStream(ctx context.Context, c *client, request uiStreamRequest) {
	manager := request.envelope.Manager
	failure := func() {
		if ctx.Err() == nil {
			requestID := ""
			if r := request.envelope.Request; r != nil {
				requestID = r.RequestID
			}
			c.sendJSON(wire.UIStreamServerEnvelope{Type: "extension_ui_stream", Kind: "error", RequestID: requestID, Manager: manager, Error: &wire.UIStreamFailure{Code: "manager_unavailable"}})
		}
	}
	if manager == "" {
		lookup, cancel := context.WithTimeout(ctx, 25*time.Second)
		var err error
		manager, err = h.defaultOwnerOrErr(lookup)
		expired := lookup.Err() != nil
		cancel()
		if err != nil || expired {
			failure()
			return
		}
	}
	c.mu.Lock()
	if len(c.uiManagers) >= 16 && !c.uiManagers[manager] {
		c.mu.Unlock()
		return
	}
	c.uiManagers[manager] = true
	c.mu.Unlock()
	select {
	case c.uiRequests <- struct{}{}:
	default:
		c.cancel()
		return
	}
	c.uiWork.Go(func() {
		defer func() { <-c.uiRequests }()
		callCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		if _, err := buswire.Call(callCtx, h.managerCaller(manager), extwire.UIStreamMethod, extwire.UIStreamCall{Who: request.who, Envelope: request.raw}); err != nil {
			failure()
		}
	})
}

func (h *Hub) uiConnectionGone(c *client) {
	if c.uiConnection == "" || (c.uiRoute == nil && len(c.uiManagers) == 0) {
		return
	}
	// The socket context has ended. Finish admitted calls before detaching pages.
	h.nodeWorkers.Go(func() {
		c.uiWork.Wait()
		who := h.uiPrincipal(c)
		c.mu.Lock()
		managers := c.uiManagers
		c.uiManagers = nil
		c.mu.Unlock()
		for manager := range managers {
			h.nodeWorkers.Go(func() {
				for range 2 {
					ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
					err := h.notifyBusContext(ctx, manager, extwire.EventUIConnectionGone, who)
					cancel()
					if !errors.Is(err, context.DeadlineExceeded) {
						return
					}
				}
			})
		}
	})
}

func init() {
	handleBusEvent(extwire.EventUIStream, func(h *Hub, bus *busConn, params json.RawMessage) {
		if len(params) > (1<<20)+(64<<10) {
			return
		}
		var target extwire.UITarget
		if json.Unmarshal(params, &target) != nil || target.Who.Hub != h.hubID() || len(target.Envelope) > 1<<20 {
			return
		}
		// This event is private: do not call broadcastRaw or add to the global log.
		h.mu.Lock()
		c := h.audienceLocked().ui[target.Who.Connection]
		_, live := h.clients[c]
		h.mu.Unlock()
		if !live || c == nil || c.role != roleFull || h.uiPrincipal(c).Principal != target.Who.Principal || !c.wants(extwire.FeatureUIStream) {
			return
		}
		manager := bus.managerID()
		c.mu.Lock()
		allowed := c.uiManagers[manager]
		c.mu.Unlock()
		if !allowed {
			return
		}
		var envelope map[string]json.RawMessage
		if json.Unmarshal(target.Envelope, &envelope) != nil || envelope == nil {
			return
		}
		delete(envelope, "event_seq")
		envelope["manager"], _ = json.Marshal(manager)
		raw, err := json.Marshal(envelope)
		if err == nil {
			c.queue(raw)
		}
	})
}
