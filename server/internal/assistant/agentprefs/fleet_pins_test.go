package agentprefs

import (
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Before the hub's first pins PinsNow is empty and LoadPins answers empty lists (they encode as []); SetPins keeps
// nil lists as empty ones and replaces the snapshot whole; LoadPins hands out a copy a caller may change.
func TestPins(t *testing.T) {
	c, _ := newPrefs(t, nil)
	if got := c.PinsNow(); !reflect.DeepEqual(got, assistantwire.Pins{}) {
		t.Fatalf("PinsNow before a sync: %#v", got)
	}
	if got, want := c.LoadPins(), (assistantwire.Pins{Spaces: []string{}, Sessions: []string{}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadPins before a sync: %#v", got)
	}
	c.SetPins(assistantwire.Pins{})
	if got, want := c.PinsNow(), (assistantwire.Pins{Spaces: []string{}, Sessions: []string{}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("nil lists: %#v", got)
	}
	pinned := assistantwire.Pins{Spaces: []string{"mac/app"}, Sessions: []string{"mac/s1", "mac/s2"}}
	c.SetPins(assistantwire.Pins{Spaces: []string{"mac/app"}, Sessions: []string{"mac/s1", "mac/s2"}})
	if got := c.PinsNow(); !reflect.DeepEqual(got, pinned) {
		t.Fatalf("PinsNow: %#v, want %#v", got, pinned)
	}
	loaded := c.LoadPins()
	loaded.Sessions[0] = "x"
	if got, want := c.LoadPins(), pinned; !reflect.DeepEqual(got, want) {
		t.Fatalf("LoadPins after its copy changed: %#v, want %#v", got, want)
	}
	c.SetPins(assistantwire.Pins{Sessions: []string{"mac/s3"}})
	if got, want := c.PinsNow(), (assistantwire.Pins{Spaces: []string{}, Sessions: []string{"mac/s3"}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("replaced whole: %#v, want %#v", got, want)
	}
}
