package subscriptions_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/subscriptions"
)

// sameRows says whether two lists of Inbox rows are the same field for field, as the Inbox reads them (their JSON).
func sameRows(t *testing.T, what string, got, want []connectorwire.InboxThing) {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if len(want) == 0 || string(g) != string(w) {
		t.Fatalf("%s:\n got %s\nwant %s", what, g, w)
	}
}

// oneConnector is a registry with only the connector under test.
type oneConnector struct{ c connectorwire.Connector }

func (o oneConnector) Find(_ context.Context, id string) (subscriptions.ConnectorInfo, bool) {
	if id != o.c.ID() {
		return subscriptions.ConnectorInfo{}, false
	}
	return subscriptions.ConnectorInfo{ID: id, Conn: o.c, Enabled: true, Status: connectorwire.StateOK}, true
}

func (o oneConnector) All(ctx context.Context) []subscriptions.ConnectorInfo {
	info, _ := o.Find(ctx, o.c.ID())
	return []subscriptions.ConnectorInfo{info}
}

// stepClock moves only when the runner sleeps or a test steps it.
type stepClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *stepClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *stepClock) Sleep(ctx context.Context, d time.Duration) error {
	c.step(d)
	return ctx.Err()
}
func (c *stepClock) step(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

// switchedRows are the rows the switched feed hands the Inbox under the connector's id.
func switchedRows(t *testing.T, svc *subscriptions.Service, id string) []connectorwire.InboxThing {
	t.Helper()
	srcs, err := svc.InboxSources(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var got []connectorwire.InboxThing
	for _, s := range srcs {
		if s.ID != id {
			continue
		}
		for _, th := range s.Things {
			if th.Kind != subscriptions.KindFailing {
				got = append(got, th)
			}
		}
	}
	return got
}
