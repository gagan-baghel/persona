package agentnaming

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost is the component's Host in its tests: the platform's fake, one machine "mac" with no assistant
// conversations, and no fleet, archive, cards or models behind it.
type fakeHost struct {
	*platformtest.FakeBase
}

var errNoFake = errors.New("agentnaming test: not faked")

func (fakeHost) ArchivedRow(context.Context, string, string) (proto.Session, bool, error) {
	return proto.Session{}, false, nil
}

func (fakeHost) Ask(context.Context, proto.Interaction) (proto.Resolution, error) {
	return proto.Resolution{}, errNoFake
}

func (fakeHost) FindAgent(context.Context, string, string) (assistantwire.Device, proto.Session, error) {
	return assistantwire.Device{}, proto.Session{}, errNoFake
}

func (fakeHost) FleetMachine(id string) (string, func(proto.Session) bool, bool) {
	if id != "mac" {
		return "", nil, false
	}
	return id, func(proto.Session) bool { return false }, true
}

func (fakeHost) FleetOn() bool { return false }

func (fakeHost) InteractionPages() InteractionPager { return nil }

func (fakeHost) IsMain(context.Context, string) bool { return false }

func (fakeHost) Models() *models.Component { return nil }

func (fakeHost) NamingPrefs(context.Context) (Prefs, bool) { return NewPrefs(true, 1, 0), true }

func (fakeHost) PublishSessions(string) {}

func (fakeHost) UseHerdrTabName(context.Context) bool { return false }

func (fakeHost) UserSpoke(error) bool { return false }

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package").
func TestNewTakesNoService(t *testing.T) {
	c := New(fakeHost{platformtest.NewBase(t)})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
}
