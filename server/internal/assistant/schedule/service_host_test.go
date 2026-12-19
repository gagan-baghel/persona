package schedule

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// serviceHost is the Host the root package's Service is for the schedule (schedule_wire.go's scheduleHost), as the
// root's tests built that Service: on the root's fake hub (fake_test.go's fakeHub, with the machine "server"), with no
// database and no settings of its own saved. A test that moved here from the root package built such a Service only to
// reach the component (#7891); it runs on this host instead, so a change to the schedule runs it without compiling the
// root.
//
// The Host is embedded nil: a method no test here needs panics instead of answering a guess, and whoever moves the next
// test adds it the way the root's Service answers it. The base is a platformtest.FakeBase.
type serviceHostStub struct{ Host }

type serviceHost struct {
	serviceHostStub
	*platformtest.FakeBase

	// hello is the hub's manager.hello answer, as the test sets it before the component is made.
	hello assistantwire.Hello
	// machines are the hub's machines, each online (the root's fake lists one per key of its sessions).
	machines []string
}

// newFakeHub is the root's fake hub, with no machine yet: the host before a component is made on it.
func newFakeHub() *serviceHost { return &serviceHost{} }

// withMachine adds the assistant's machine "server".
func (h *serviceHost) withMachine() *serviceHost {
	h.machines = append(h.machines, "server")
	h.hello.Assistant.MachineID = "server"
	return h
}

// newServiceVia is the root's New(Options{Hub: h}): the schedule on h, a Host over the fake hub f (f itself, or a test's
// wrapper of it), with st as its store (nil: no database). It asks h for no hello, where the root's New asked for one
// while it built the Service: a test that counts h's hellos counts one fewer than it did in the root.
func newServiceVia(t testing.TB, h Host, f *serviceHost, st platform.Store) *Component {
	t.Helper()
	b := platformtest.NewBase(t)
	b.SetStore(st)
	b.SetHello(f.hello)
	b.SetLocation(time.Local) // the root's location with no time zone saved: this machine's
	var devices []assistantwire.Device
	for _, id := range f.machines {
		devices = append(devices, assistantwire.Device{ID: id, Online: true})
	}
	b.SetDevices(devices...)
	f.FakeBase = b
	return New(h)
}

// The root's schedule helpers (testkit_schedule_test.go) the moved tests use. The root keeps its own for the tests that
// stay.

func setTasks(c *Component, tasks ...Task) *Schedule {
	sc := c.LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks = tasks
	sc.Mu.Unlock()
	return sc
}

func taskByID(c *Component, id string) (Task, bool) {
	sc := c.LoadSchedule(context.Background())
	sc.Mu.Lock()
	defer sc.Mu.Unlock()
	if i := sc.IndexLocked(id); i >= 0 {
		return sc.Tasks[i], true
	}
	return Task{}, false
}

func TestEveningClockForDayRecap(t *testing.T) {
	host := newFakeHub()
	c := newServiceVia(t, host, host, nil)
	ctx := t.Context()
	if h, m := c.EveningClock(ctx); h != 21 || m != 30 {
		t.Fatalf("default %d:%d", h, m)
	}
	setTasks(c, Task{ID: "evening", Time: "19:15", Enabled: false})
	if h, m := c.EveningClock(ctx); h != 19 || m != 15 {
		t.Fatalf("off %d:%d", h, m)
	}
	setTasks(c)
	if h, m := c.EveningClock(ctx); h != -1 || m != -1 {
		t.Fatalf("without one %d:%d", h, m)
	}
}
