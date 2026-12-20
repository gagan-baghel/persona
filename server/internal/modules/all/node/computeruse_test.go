//go:build !persona_without_computer_use && !persona_core_only

package node

import (
	"context"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/computerport"
)

func init() { want = append(want, "computer-use") }

// The composition adapter satisfies the strong-typed port contracts (no map[string]any degradation).
var (
	_ computerport.CuaBridge     = cuaBridge{}
	_ computerport.CuaGateBridge = cuaGate{}
)

// Default build: the cua bridge and its gate are present with the zero (all-on) switch and hidden when the hub
// switched computer-use off.
func TestComputerUseCuaPortFollowsSwitch(t *testing.T) {
	if computerport.Cua(moduleswitch.Set{}) == nil {
		t.Fatal("cua bridge missing in the default build")
	}
	if computerport.CuaGate(moduleswitch.Set{}) == nil {
		t.Fatal("cua gate missing in the default build")
	}
	off := moduleswitch.Off("computer-use")
	if computerport.Cua(off) != nil {
		t.Fatal("cua bridge handed out while computer-use is switched off")
	}
	if computerport.CuaGate(off) != nil {
		t.Fatal("cua gate handed out while computer-use is switched off")
	}
}

// The LCU backend's missing inspect method crosses the boundary as the core sentinel so builtinCall maps it to
// CodeUnknownMethod.
func TestComputerUseCuaInspectUnknownMethodSentinel(t *testing.T) {
	b := computerport.Cua(moduleswitch.Set{})
	if b == nil {
		t.Fatal("cua bridge missing")
	}
	_, err := b.Inspect(context.Background(), []byte(`{"backend":"lcu"}`))
	if !errors.Is(err, computerport.ErrNoBuiltinMethod) {
		t.Fatalf("LCU inspect error = %v, want computerport.ErrNoBuiltinMethod", err)
	}
}
