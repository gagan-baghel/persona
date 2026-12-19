// Package platform is what every component of the assistant gets from the assistant itself (docs/server/architecture.md
// "The assistant root package"): the store, the user's language and time zone, calls to the user's machines and to
// the hub's apps, the machines and their sessions, telling the apps what changed, pushes, the run's context and the
// log. A component declares its own Host, which embeds Base and adds what it takes from other components; the root
// package's *Service implements Base (platform_host.go), and platformtest has a fake for a component's tests.
//
// Base holds only what many parts of the assistant call. Something one component needs goes in that component's Host.
// The package declares no behaviour, only the interfaces and the types they name, so it is a library: it does nothing
// of its own for an application layer to show (docs/server/architecture.md "Layers").
//
//persona:layer library
package platform

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Base is the assistant's shared capabilities, as a component reaches them.
type Base interface {
	// Store is the assistant's durable state; nil when it runs without a database.
	Store() Store
	// Lang is the user's language, for texts written when no request is in front of the assistant.
	Lang(ctx context.Context) i18n.Lang
	// Location is the user's time zone (the setting), else this machine's.
	Location(ctx context.Context) *time.Location
	// Hello is the hub's last manager.hello answer; empty when the hub could not be asked.
	Hello(ctx context.Context) assistantwire.Hello
	// Call is a device.call to one of the user's machines, its answer read into out (nil: not read).
	Call(ctx context.Context, device, method string, params, out any) error
	// AppCall is an app.call to an app the hub runs, its answer read into out (nil: not read).
	AppCall(ctx context.Context, app, method string, params, out any) error
	// Session is one session as its machine lists it; false when there is none.
	Session(ctx context.Context, machine, id string) (proto.Session, bool)
	// Sessions are a machine's sessions as the apps get them; assistantwire.ErrNoDevice for a machine the hub lacks.
	Sessions(ctx context.Context, machine string) ([]proto.Session, error)
	// Device is the user's machine by id; false when the hub has none.
	Device(ctx context.Context, id string) (assistantwire.Device, bool)
	// DeviceList is the user's machines, the hub's inventory over the bus. It is not named Devices, which the hub's
	// store guard (hub/store_tables_guard_test.go) reads as a component asking its store for the hub's devices table.
	DeviceList(ctx context.Context) []assistantwire.Device
	// Publish reports the assistant's whole snapshot to the hub after a change.
	Publish(ctx context.Context)
	// Event tells the apps what changed (ws.broadcast); an event about a deleted conversation goes to nobody.
	Event(ctx context.Context, ev map[string]any)
	// Push asks the hub to push n to the user.
	Push(ctx context.Context, n assistantwire.Notification)
	// RunCtx ends when the assistant stops.
	RunCtx() context.Context
	// Logf writes to the assistant's log.
	Logf(format string, args ...any)
	// WebBase is the web app's public address without a trailing slash; "" when none is set.
	WebBase(ctx context.Context) string
}
