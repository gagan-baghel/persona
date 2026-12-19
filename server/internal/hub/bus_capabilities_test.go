package hub

import (
	"bytes"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Keep distinct nonempty capabilities up to the bound and report overflow.
func TestCapabilityListBounds(t *testing.T) {
	var in []string
	for i := range maxManagerCapabilities + 1 {
		in = append(in, fmt.Sprintf("cap.%d", i))
	}
	in = append([]string{"", "  ", strings.Repeat("x", 65), "cap.0"}, in...)
	in = append(in, "cap.0", fmt.Sprintf("cap.%d", maxManagerCapabilities), "  ", strings.Repeat("y", 65), fmt.Sprintf("cap.%d", maxManagerCapabilities))
	out, cut := capabilityList(in)
	if len(out) != maxManagerCapabilities || out[0] != "cap.0" || out[len(out)-1] != fmt.Sprintf("cap.%d", maxManagerCapabilities-1) {
		t.Fatalf("kept %d: first %q, last %q", len(out), out[0], out[len(out)-1])
	}
	// what is cut is only the well-formed names past the limit, each once: the ones the log names
	if want := []string{fmt.Sprintf("cap.%d", maxManagerCapabilities)}; !slices.Equal(cut, want) {
		t.Fatalf("cut %q, want %q", cut, want)
	}
	if _, cut := capabilityList(in[:maxManagerCapabilities]); len(cut) != 0 {
		t.Fatalf("a hello within the limit cut %q", cut)
	}
}

// Keep room in a real manager hello for the next capability.
func TestManagerHelloCapabilitiesFit(t *testing.T) {
	h, server, _ := newBusHub(t)
	dialAssistant(t, h, server.URL, false)
	var n int
	var feedTail bool
	eventually(t, 5*time.Second, "the manager's hello", func() bool {
		h.bus.mu.Lock()
		defer h.bus.mu.Unlock()
		for _, c := range h.bus.current {
			if c != nil && len(c.presence.Capabilities) > 0 {
				n = len(c.presence.Capabilities)
				feedTail = slices.Contains(c.presence.Capabilities, assistantwire.CapabilityFeedTail)
				return true
			}
		}
		return false
	})
	requireThat(t, n+8 <= maxManagerCapabilities, "the manager's hello has %d capabilities and the hub keeps %d: raise maxManagerCapabilities", n, maxManagerCapabilities)
	requireThat(t, feedTail, "the manager's hello is missing %s", assistantwire.CapabilityFeedTail)
}

// Accept an oversized hello and log the discarded names.
func TestManagerHelloLogsCutCapabilities(t *testing.T) {
	h, srv, _ := newBusHub(t)
	var logMu sync.Mutex
	var logs bytes.Buffer
	h.logger = log.New(lockedWriter{mu: &logMu, w: &logs}, "", 0)
	m := connectStateManager(t, h, srv, "m-cut")
	caps := []string{assistantwire.CapabilityConfigOwn}
	for i := range maxManagerCapabilities + 1 {
		caps = append(caps, fmt.Sprintf("cap.%d", i))
	}
	features := caps[1:]
	requireNoError(t, m.call(t, busHello, map[string]any{"id": m.id, "capabilities": caps, "features": features}, nil))
	logMu.Lock()
	got := logs.String()
	logMu.Unlock()
	want := fmt.Sprintf("bus: [m-cut] hello names %d capabilities and the hub keeps %d: dropped cap.%d, cap.%d",
		maxManagerCapabilities+2, maxManagerCapabilities, maxManagerCapabilities-1, maxManagerCapabilities)
	requireThat(t, strings.Contains(got, want), "log %q lacks %q", got, want)
	// the hello's module features go through the same bound, and their cut is told the same way
	want = fmt.Sprintf("bus: [m-cut] hello names %d features and the hub keeps %d: dropped cap.%d",
		maxManagerCapabilities+1, maxManagerCapabilities, maxManagerCapabilities)
	requireThat(t, strings.Contains(got, want), "log %q lacks %q", got, want)

	logMu.Lock()
	logs.Reset()
	logMu.Unlock()
	requireNoError(t, m.call(t, busHello, map[string]any{"id": m.id, "capabilities": caps[:3]}, nil))
	logMu.Lock()
	got = logs.String()
	logMu.Unlock()
	requireThat(t, !strings.Contains(got, "dropped"), "a hello within the limit logged a cut: %q", got)
}
