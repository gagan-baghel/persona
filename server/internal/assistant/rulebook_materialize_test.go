//go:build !assistant_shard || assistant_tools_prompts

package assistant

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/rulebooks"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// viewDevices records assistant.view_materialize calls and answers them, or fails them as an offline computer.
type viewDevices struct {
	mu      sync.Mutex
	offline bool
	got     []assistantwire.ViewMaterializeRequest
}

func (d *viewDevices) callNode(_ context.Context, id, method string, raw json.RawMessage) (json.RawMessage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if method != assistantwire.MethodViewMaterialize {
		return json.RawMessage(`{}`), nil
	}
	if d.offline {
		return nil, apierr.ErrOffline
	}
	var req assistantwire.ViewMaterializeRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return nil, err
	}
	d.got = append(d.got, req)
	return json.Marshal(assistantwire.ViewMaterializeResponse{TargetSlug: req.TargetSlug, Rev: req.Rev, ActiveWritten: true})
}

func (d *viewDevices) calls() []assistantwire.ViewMaterializeRequest {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]assistantwire.ViewMaterializeRequest(nil), d.got...)
}

func viewRulebook() assistantwire.RulebookConfig {
	cfg := exampleRulebook()
	cfg.Materialize = assistantwire.RulebookMaterialize{Enabled: true, MachineID: "box", TargetSlug: "example-view"}
	return cfg
}

func TestSendRulebookViewSkipsWhatWasConfirmedAndFollowsExpiry(t *testing.T) {
	s := newStorelessService(t, newFakeHub())
	d := &viewDevices{}
	s.devs = &devicesOver{Devices: &fakeDevices{}, callNode: d.callNode}
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	expires := now.Add(10 * time.Minute)
	temporary := exampleRule("e-2", "style", "temp", 1, "Temporary rule.")
	temporary.ExpiresAt = expires
	entries := []proto.AssistantEntry{exampleRule("e-1", "style", "keep", 1, "Lasting rule."), temporary}
	cfg := viewRulebook()

	s.rulebooks().SendView(ctx, cfg, entries, now, rulebooks.ViewExpiry, false)
	got := d.calls()
	if len(got) != 1 || got[0].TargetSlug != "example-view" || got[0].Rev != 2 || got[0].Reason != rulebooks.ViewExpiry {
		t.Fatalf("first push: %+v", got)
	}
	r := rulebooks.Render(cfg, entries, now)
	if got[0].ActiveSHA256 != r.ActiveSHA256 || got[0].ActiveMarkdown != r.ActiveMarkdown {
		t.Fatalf("push does not carry the rendering")
	}
	// The 15-minute check with nothing changed: no push.
	s.rulebooks().SendView(ctx, cfg, entries, now.Add(5*time.Minute), rulebooks.ViewExpiry, false)
	if n := len(d.calls()); n != 1 {
		t.Fatalf("unchanged view pushed again: %d calls", n)
	}
	// Past the temporary rule's expiry the digest moves: pushed.
	s.rulebooks().SendView(ctx, cfg, entries, now.Add(15*time.Minute), rulebooks.ViewExpiry, false)
	if got = d.calls(); len(got) != 2 || got[1].ActiveSHA256 == got[0].ActiveSHA256 {
		t.Fatalf("expiry not pushed: %+v", got)
	}
	// A change pushes even the same view (the node skips it without writing).
	s.rulebooks().SendView(ctx, cfg, entries, now.Add(15*time.Minute), rulebooks.ViewChange, true)
	if n := len(d.calls()); n != 3 {
		t.Fatalf("forced push: %d calls", n)
	}
}

func TestRulebookViewOfflineIsSentOnReconnect(t *testing.T) {
	s := newStorelessService(t, newFakeHub())
	d := &viewDevices{offline: true}
	s.devs = &devicesOver{Devices: &fakeDevices{}, callNode: d.callNode}
	ctx := context.Background()
	now := time.Now()
	s.rulebooks().SendView(ctx, viewRulebook(), []proto.AssistantEntry{exampleRule("e-1", "style", "keep", 1, "Rule.")}, now, rulebooks.ViewChange, true)
	pending := s.rulebooks().ViewPending("box", "example-book")
	if !pending {
		t.Fatal("an offline push is not pending")
	}

	pushed := make(chan string, 4)
	s.rulebooks().UseViewPush(func(_ context.Context, slug, reason string, force bool) {
		if reason == rulebooks.ViewReconnect && force {
			pushed <- slug
		}
	})
	connected := now.Add(time.Minute)
	s.rulebooks().ViewsListed(ctx, DeviceSessions{MachineID: "box", Connected: connected})
	select {
	case slug := <-pushed:
		if slug != "example-book" {
			t.Fatalf("pushed %q", slug)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the pending view was not pushed on reconnect")
	}
	// The same connection listed again, or another computer: nothing more.
	s.rulebooks().ViewsListed(ctx, DeviceSessions{MachineID: "box", Connected: connected})
	s.rulebooks().ViewsListed(ctx, DeviceSessions{MachineID: "other", Connected: connected})
	select {
	case slug := <-pushed:
		t.Fatalf("pushed %q again", slug)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRulebookViewChangesAreDebounced(t *testing.T) {
	t.Cleanup(rulebooks.UseViewDebounce(50 * time.Millisecond))
	s := newStorelessService(t, newFakeHub())
	var mu sync.Mutex
	var pushes []string
	done := make(chan struct{}, 4)
	s.rulebooks().UseViewPush(func(_ context.Context, slug, reason string, force bool) {
		mu.Lock()
		pushes = append(pushes, slug+" "+reason)
		mu.Unlock()
		done <- struct{}{}
	})
	for range 5 {
		s.rulebooks().MarkViewChanged("example-book")
	}
	s.rulebooks().MarkViewChanged("other-book")
	for range 2 {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("debounced push never came")
		}
	}
	select {
	case <-done:
		t.Fatal("a burst of changes pushed more than once")
	case <-time.After(200 * time.Millisecond):
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pushes) != 2 {
		t.Fatalf("pushes %v", pushes)
	}
	for _, p := range pushes {
		if p != "example-book change" && p != "other-book change" {
			t.Fatalf("push %q", p)
		}
	}
}
