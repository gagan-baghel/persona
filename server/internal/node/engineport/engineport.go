// Package engineport connects optional terminal host drivers to the node through its module switch.
//
//persona:layer library
package engineport

import (
	"context"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

type logFunc = func(string, ...any)

// Driver binds a trusted, in-process terminal factory and an independent
// availability check. Only the node adapts them to host.Host and proto.Engine.
type Driver struct {
	kind  string
	open  func(logFunc) host.Host
	probe func(context.Context) (available bool, version string)
}

// NewDriver lets a driver package return its own concrete host. Keep the
// original instance so the node can discover its optional capabilities.
func NewDriver[H host.Host](kind string, open func(logFunc) H,
	probe func(context.Context) (available bool, version string)) Driver {
	return Driver{
		kind:  kind,
		open:  func(logf logFunc) host.Host { return open(logf) },
		probe: probe,
	}
}

type Drivers struct{ byKind map[string]Driver }

// NewDrivers runs at assembly time. A kind must be selectable by engine.use and
// recognizable in saved pane IDs. The node resolves its built-ins first.
func NewDrivers(drivers ...Driver) Drivers {
	byKind := make(map[string]Driver, len(drivers))
	for _, driver := range drivers {
		kind := driver.kind
		if !proto.IsEngineHost(kind) || !slices.Contains(host.Kinds, kind) {
			panic(fmt.Sprintf("engineport: invalid driver kind %q", kind))
		}
		if _, exists := byKind[kind]; exists {
			panic(fmt.Sprintf("engineport: duplicate driver kind %q", kind))
		}
		byKind[kind] = driver
	}
	return Drivers{byKind: byKind}
}

func (drivers Drivers) Has(kind string) bool {
	_, ok := drivers.byKind[kind]
	return ok
}

// Open returns a fresh host for a configured engine, or nil if absent.
func (drivers Drivers) Open(kind string, logf logFunc) host.Host {
	driver, ok := drivers.byKind[kind]
	if !ok {
		return nil
	}
	return driver.open(logf)
}

// Probe keeps the same identity even when a driver was omitted or switched off.
// A stopped daemon can still report its installed binary's version.
func (drivers Drivers) Probe(ctx context.Context, kind string) proto.Engine {
	row := proto.Engine{ID: kind, Name: proto.EngineNames[kind]}
	if driver, ok := drivers.byKind[kind]; ok {
		row.Available, row.Version = driver.probe(ctx)
	}
	return row
}

var port = moduleswitch.NewPort[Drivers]("node/engineport")

func Provide(module string, drivers ...Driver) { port.Provide(module, NewDrivers(drivers...)) }

func Get(set moduleswitch.Set) (Drivers, bool) { return port.Get(set) }
