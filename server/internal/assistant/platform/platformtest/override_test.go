package platformtest_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repositorystore"
	"github.com/nwverse/persona/server/internal/db"
)

// settingFake replaces the database's Setting, which DBOverride forwards.
type settingFake struct{}

func (settingFake) Setting(context.Context, string, any) (bool, error) {
	return false, errors.New("from the fake")
}

// unforwardedFake replaces a database method DBOverride does not forward.
type unforwardedFake struct{}

func (unforwardedFake) LiveShareIDs(context.Context) ([]string, error) { return nil, nil }

// strayFake has a method the database does not have.
type strayFake struct{}

func (strayFake) NotAStoreMethod() {}

func TestStoreOverrideSendsTheFakesMethodToTheFake(t *testing.T) {
	var st platform.Store = platformtest.OverrideDB(nil, settingFake{})
	if _, err := st.Setting(t.Context(), "any", nil); err == nil || err.Error() != "from the fake" {
		t.Fatalf("Setting = %v, want the fake's error", err)
	}
}

func TestStoreOverrideRefusesAFakeMethodItWouldNotCall(t *testing.T) {
	for name, fake := range map[string]any{"not forwarded": unforwardedFake{}, "not a store method": strayFake{}} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatal("OverrideDB took a fake method the store would never call")
				}
			}()
			platformtest.OverrideDB(nil, fake)
		})
	}
}

// The code type-asserts the store to optional interfaces, so the override must have exactly its base's methods.
func TestStoreOverrideKeepsItsBasesMethods(t *testing.T) {
	for _, c := range []struct{ override, base reflect.Type }{
		{reflect.TypeFor[platformtest.DBOverride](), reflect.TypeFor[*db.DB]()},
		{reflect.TypeFor[platformtest.RepoOverride](), reflect.TypeFor[*repositorystore.Store]()},
	} {
		if got, want := methodNames(c.override), methodNames(c.base); !reflect.DeepEqual(got, want) {
			t.Errorf("%v has %d methods, %v has %d", c.override, len(got), c.base, len(want))
		}
	}
}

func methodNames(t reflect.Type) []string {
	out := make([]string, t.NumMethod())
	for i := range out {
		out[i] = t.Method(i).Name
	}
	return out
}
