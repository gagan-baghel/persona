package hub

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devicewire"
)

const featureDevicePrefs = "device_prefs_v1"

// devicePrefSocket holds an address and outstanding receipts for a single live socket, under client.mu.
type devicePrefSocket struct {
	target  assistantwire.DevicePrefTarget
	pending map[devicewire.DevicePrefCallID]chan devicewire.DevicePrefResult
}

func (c *client) readyDevicePrefs(raw []byte) {
	var msg devicewire.DevicePrefReady
	if c.role != roleFull || strings.HasPrefix(c.device, "pair_") || json.Unmarshal(raw, &msg) != nil || !msg.Kind.Valid() {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.meta.Platform == "web" && c.devicePrefs.target.ID == "" {
		c.devicePrefs.target.ID = devicewire.DevicePrefTargetID(randomHex(12))
		c.devicePrefs.target.Kind = msg.Kind
	}
}

func (c *client) receiveDevicePref(raw []byte) {
	var msg devicewire.DevicePrefReceipt
	if json.Unmarshal(raw, &msg) != nil {
		return
	}
	c.mu.Lock()
	ch := c.devicePrefs.pending[msg.CallID]
	delete(c.devicePrefs.pending, msg.CallID)
	c.mu.Unlock()
	if ch != nil {
		ch <- msg.Result
	}
}

func (h *Hub) devicePrefClients(yield func(*client, assistantwire.DevicePrefTarget) bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		c.mu.Lock()
		target := c.devicePrefs.target
		c.mu.Unlock()
		if target.ID == "" || h.socketUnavailableLocked(c) {
			continue
		}
		select {
		case <-c.done:
			continue
		default:
		}
		if !yield(c, target) {
			return
		}
	}
}

func (h *Hub) devicePrefTargets() assistantwire.DevicePrefTargets {
	targets := []assistantwire.DevicePrefTarget{}
	for _, target := range h.devicePrefClients {
		targets = append(targets, target)
	}
	slices.SortFunc(targets, func(a, b assistantwire.DevicePrefTarget) int { return strings.Compare(string(a.ID), string(b.ID)) })
	return assistantwire.DevicePrefTargets{Targets: targets}
}

func (h *Hub) relayDevicePref(ctx context.Context, raw json.RawMessage) (assistantwire.DevicePrefReply, error) {
	var call assistantwire.DevicePrefCall
	if err := json.Unmarshal(raw, &call); err != nil {
		return assistantwire.DevicePrefReply{}, err
	}
	if !call.Query.Key.Valid() || call.Query.Change != nil && (!call.Query.Change.Before.Valid() || !call.Query.Change.After.Valid()) {
		return assistantwire.DevicePrefReply{DevicePrefResult: devicewire.DevicePrefResult{Status: devicewire.DevicePrefStatusInvalid}}, nil
	}
	var c *client
	var target assistantwire.DevicePrefTarget
	for live, candidate := range h.devicePrefClients {
		if candidate.ID == call.Target {
			c, target = live, candidate
			break
		}
	}
	if c == nil {
		return assistantwire.DevicePrefReply{DevicePrefResult: devicewire.DevicePrefResult{Status: devicewire.DevicePrefStatusOffline}}, nil
	}
	// Wait outside the clients lock so a disconnect or other socket can advance.
	return assistantwire.DevicePrefReply{Target: target, DevicePrefResult: c.queueDevicePref(ctx, call.Query)}, nil
}

func (c *client) queueDevicePref(ctx context.Context, query devicewire.DevicePrefQuery) devicewire.DevicePrefResult {
	unconfirmed := devicewire.DevicePrefResult{Status: devicewire.DevicePrefStatusUnconfirmed}
	offline := devicewire.DevicePrefResult{Status: devicewire.DevicePrefStatusOffline}
	select {
	case <-c.done:
		return offline
	default:
	}
	if ctx.Err() != nil {
		return unconfirmed
	}
	req := devicewire.DevicePrefRequest{
		Type: devicewire.DevicePrefFrameDevicePrefRequest, CallID: devicewire.DevicePrefCallID(randomHex(12)), Query: query,
	}
	reply := make(chan devicewire.DevicePrefResult, 1)
	c.mu.Lock()
	if c.devicePrefs.pending == nil {
		c.devicePrefs.pending = make(map[devicewire.DevicePrefCallID]chan devicewire.DevicePrefResult)
	}
	c.devicePrefs.pending[req.CallID] = reply
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.devicePrefs.pending, req.CallID)
		c.mu.Unlock()
	}()
	raw, _ := json.Marshal(req)
	if !c.queue(raw) {
		return offline
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	select {
	case result := <-reply:
		return result
	case <-c.done:
	case <-ctx.Done():
	}
	// A disconnect or timeout after dispatch leaves the outcome uncertain. Never resend.
	select {
	case result := <-reply:
		return result
	default:
		return unconfirmed
	}
}
