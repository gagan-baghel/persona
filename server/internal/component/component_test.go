package component_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/component"
)

func TestDomainRules(t *testing.T) { domainrules.Check(t) }

func TestBroadcastUsesDeclaredEvents(t *testing.T) {
	declaration := component.Declaration{ID: "reports", WSEvents: []string{"reports.changed"}}
	c, err := component.New("http://hub.example", "example-token", declaration, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	declaration.WSEvents[0] = "changed"
	if err := c.Broadcast("reports.changed", nil); !errors.Is(err, bus.ErrOffline) {
		t.Fatalf("declared event while offline: %v", err)
	}
	if err := c.Broadcast("changed", nil); err == nil || errors.Is(err, bus.ErrOffline) {
		t.Fatalf("undeclared event: %v", err)
	}
}
