package managerhost

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nwverse/persona/server/internal/devices"
)

type nodeExtensions interface {
	Available() bool
	Serving() int64
	BusySessions() int64
	Own(context.Context, string) map[string]json.RawMessage
	NodeConnected(string)
	NodeEvent(string, string, json.RawMessage) bool
}

type usageExtensions interface {
	UsageQuery(context.Context, string, string) (json.RawMessage, error)
	DirectUsageSources() []devices.DirectUsageSource
	DirectUsageQuery(context.Context, devices.DirectUsageSource) (json.RawMessage, error)
}

type devicePorts interface {
	nodeExtensions
	usageExtensions
}

func (peers *Peers) Serving() int64 {
	if current := peers.host.Load(); current != nil {
		return current.Serving()
	}
	return 0
}

func (peers *Peers) BusySessions() int64 {
	if current := peers.host.Load(); current != nil {
		return current.BusySessions()
	}
	return 0
}

func (peers *Peers) ready() *generation {
	if current := peers.host.Load(); current != nil && current.Available() {
		return current
	}
	return nil
}

var errUnavailable = errors.New("extensions are not running")

func (peers *Peers) devices(opts devices.Options) devices.Options {
	forwardConnected := func(next func(string)) func(string) {
		return func(machine string) {
			current := peers.host.Load()
			if next != nil {
				next(machine)
			}
			if current != nil && peers.host.Load() == current {
				defer peers.contain()
				current.NodeConnected(machine)
			}
		}
	}
	opts.OnConnected = forwardConnected(opts.OnConnected)
	opts.OnResumed = forwardConnected(opts.OnResumed)
	opts.Own = func(ctx context.Context, machine string) map[string]json.RawMessage {
		if current := peers.ready(); current != nil {
			defer peers.contain()
			return current.Own(ctx, machine)
		}
		return nil
	}
	opts.OnEvent = func(machine, event string, params json.RawMessage) bool {
		if current := peers.ready(); current != nil {
			defer peers.contain()
			return current.NodeEvent(machine, event, params)
		}
		return false
	}
	opts.UsageExtension = func(ctx context.Context, id, launcher string) (result json.RawMessage, err error) {
		err = errUnavailable
		if current := peers.ready(); current != nil {
			defer peers.contain()
			return current.UsageQuery(ctx, id, launcher)
		}
		return nil, err
	}
	opts.DirectUsageSources = func() []devices.DirectUsageSource {
		if current := peers.ready(); current != nil {
			defer peers.contain()
			return current.DirectUsageSources()
		}
		return nil
	}
	opts.DirectUsageQuery = func(ctx context.Context, source devices.DirectUsageSource) (result json.RawMessage, err error) {
		err = errUnavailable
		if current := peers.ready(); current != nil {
			defer peers.contain()
			return current.DirectUsageQuery(ctx, source)
		}
		return nil, err
	}
	return opts
}
