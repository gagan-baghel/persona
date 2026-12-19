package inboxtranslate

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// fakeHost is the component's Host in its tests: the platform's fake, and no inbox, mail or model behind it. A test
// that needs one of those answers gives this struct the field that says it.
type fakeHost struct {
	*platformtest.FakeBase
}

var errNoFake = errors.New("inboxtranslate test: not faked")

func (fakeHost) MailBody(context.Context, assistantwire.InboxMailRef) (assistantwire.InboxMailMessage, error) {
	return assistantwire.InboxMailMessage{}, errNoFake
}

func (fakeHost) MailGeneration(string) uint32 { return 0 }

func (fakeHost) ModelJSON(context.Context, string, string, string, int, any) error { return errNoFake }

func (fakeHost) Models() *models.Component { return nil }

func (fakeHost) StoredMailTranslation(context.Context, assistantwire.InboxMailRef, string, string) (MailTranslation, bool) {
	return MailTranslation{}, false
}

// New builds the component on a fake Host alone, so the component's tests compile and run without the assistant's root
// package, which is what a component is for (docs/server/architecture.md "The assistant root package").
func TestNewTakesNoService(t *testing.T) {
	c := New(fakeHost{platformtest.NewBase(t)})
	if c.host.Store() == nil {
		t.Fatal("the component's Host hands it no store")
	}
}
