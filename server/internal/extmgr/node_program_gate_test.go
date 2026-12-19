package extmgr

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
)

// newAdvertiseGateManager builds a full-hub manager (the computer-use switch is on) with the ego and cua extensions
// enabled for one Mac whose node.info advertises the given built-in programs. It returns the Mac; the caller changes
// the advertised list per case. The node is modeled as the legacy generation (no builtin_handoffs marker), so an
// empty list means "unknown".
func newAdvertiseGateManager(t *testing.T, programs []string) (*Manager, *Machine) {
	t.Helper()
	return newAdvertiseGateManagerWithMarker(t, programs, nil)
}

// newModernAdvertiseGateManager is the modern-node variant: it always advertises builtin_handoffs, so an empty
// builtin_programs list is an authoritative trimmed result.
func newModernAdvertiseGateManager(t *testing.T, programs []string) (*Manager, *Machine) {
	t.Helper()
	return newAdvertiseGateManagerWithMarker(t, programs, []string{"imessage"})
}

func newAdvertiseGateManagerWithMarker(t *testing.T, programs, handoffs []string) (*Manager, *Machine) {
	t.Helper()
	h := newTestManagerWithModules(t, moduleswitch.Set{}) // full hub: every module on
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	ctx := context.Background()
	for _, id := range []string{egoExtensionID, cuaExtensionID} {
		if err := h.extensions.reg.SetEnabled(ctx, id, true, "test"); err != nil {
			t.Fatal(err)
		}
		if err := h.extensions.reg.SetConfig(ctx, id, json.RawMessage(`{"machines":["mac"]}`), "test"); err != nil {
			t.Fatal(err)
		}
	}
	m := newMachine(h, MachineConfig{ID: "mac", Name: "mac"})
	m.mu.Lock()
	m.info = proto.NodeInfo{OS: "darwin", BuiltinPrograms: programs, BuiltinHandoffs: handoffs}
	m.online = true
	m.mu.Unlock()
	h.fleetMu.Lock()
	h.machines, h.byID["mac"] = append(h.machines, m), m
	h.fleetMu.Unlock()
	return h, m
}

// A full hub managing a trimmed node must hide both the ego and cua state and tool surfaces when the node's
// builtin_programs is non-empty but omits the program. An empty list is the legacy-node path and keeps the surfaces;
// a modern node's authoritative empty list (builtin_handoffs present) hides them.
func TestSurfacesFollowNodeAdvertisedPrograms(t *testing.T) {
	for _, tc := range []struct {
		name         string
		modern       bool
		programs     []string
		wantBrowser  bool // ego surface present
		wantComputer bool // cua surface present
	}{
		{"trimmed node lists other programs", false, []string{"imessage", "iphone"}, false, false},
		{"trimmed node lists cua but not ego", false, []string{cuaExtensionID, "imessage"}, false, true},
		{"legacy node sends no list", false, nil, true, true},
		{"modern node sends authoritative empty list", true, []string{}, false, false},
		{"modern core-only node lists imessage only", true, []string{"imessage"}, false, false},
		{"modern node advertises both", true, []string{"cua", egoExtensionID, "imessage"}, true, true},
		{"node advertises both", false, []string{"cua", egoExtensionID, "imessage"}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var h *Manager
			var m *Machine
			if tc.modern {
				h, m = newModernAdvertiseGateManager(t, tc.programs)
			} else {
				h, m = newAdvertiseGateManager(t, tc.programs)
			}

			if got := h.browserOf(m) != nil; got != tc.wantBrowser {
				t.Errorf("browserOf present=%v, want %v", got, tc.wantBrowser)
			}
			if got := h.browserTools() != nil; got != tc.wantBrowser {
				t.Errorf("browserTools present=%v, want %v", got, tc.wantBrowser)
			}
			if got := h.computerOf(m) != nil; got != tc.wantComputer {
				t.Errorf("computerOf present=%v, want %v", got, tc.wantComputer)
			}
			if got := h.operable(m); got != tc.wantComputer {
				t.Errorf("operable=%v, want %v", got, tc.wantComputer)
			}
			if got := h.computerTools() != nil; got != tc.wantComputer {
				t.Errorf("computerTools present=%v, want %v", got, tc.wantComputer)
			}
		})
	}
}

// A trimmed Mac among several must not hide the global tools when another configured Mac is capable or legacy.
func TestToolsStayWhenOneConfiguredMacAdvertises(t *testing.T) {
	h := newTestManagerWithModules(t, moduleswitch.Set{})
	h.store = newExtensionStore()
	startTestExtensions(t, h)
	ctx := context.Background()
	for _, id := range []string{egoExtensionID, cuaExtensionID} {
		_ = h.extensions.reg.SetEnabled(ctx, id, true, "test")
		_ = h.extensions.reg.SetConfig(ctx, id, json.RawMessage(`{"machines":["trimmed","legacy"]}`), "test")
	}
	addMac := func(id string, programs []string) {
		m := newMachine(h, MachineConfig{ID: id, Name: id})
		m.mu.Lock()
		m.info = proto.NodeInfo{OS: "darwin", BuiltinPrograms: programs}
		m.mu.Unlock()
		h.fleetMu.Lock()
		h.machines, h.byID[id] = append(h.machines, m), m
		h.fleetMu.Unlock()
	}
	addMac("trimmed", []string{"imessage"})
	addMac("legacy", nil)
	if h.browserTools() == nil || h.computerTools() == nil {
		t.Fatal("one legacy/capable configured Mac must keep the tool surfaces")
	}
}

// Concurrent readers of the per-machine and global gates against a trimmed and a legacy node must be race-free.
func TestNodeProgramGateConcurrentReaders(t *testing.T) {
	trimmedH, trimmed := newAdvertiseGateManager(t, []string{"imessage", "iphone"})
	legacyH, legacy := newAdvertiseGateManager(t, nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 60 {
				_ = trimmedH.browserOf(trimmed)
				_ = trimmedH.computerOf(trimmed)
				_ = trimmedH.operable(trimmed)
				_ = trimmedH.browserTools()
				_ = trimmedH.computerTools()
				_ = legacyH.browserOf(legacy)
				_ = legacyH.computerOf(legacy)
				_ = legacyH.browserTools()
				_ = legacyH.computerTools()
			}
		}()
	}
	wg.Wait()
}
