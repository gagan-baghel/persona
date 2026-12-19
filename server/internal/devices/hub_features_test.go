package devices

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

func TestConfigureNodeForwardsHubFeatures(t *testing.T) {
	_, _, m, _ := dirsHub(t)
	f := connectDirsNode(t, m)
	features := []string{nodeproto.PersonaContracts, "future_feature"}
	raw, _ := json.Marshal(features)
	for _, tt := range []struct {
		name  string
		reply *devicewire.ConnectedReply
		want  []string
	}{
		{"current hub", &devicewire.ConnectedReply{Configure: map[string]json.RawMessage{"hub_features": raw}}, features},
		{"old hub reconnect", &devicewire.ConnectedReply{}, []string{}},
		{"hub unavailable", nil, []string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m.configureNode(context.Background(), m.peer, tt.reply, true)
			f.mu.Lock()
			last := f.configure[len(f.configure)-1]
			f.mu.Unlock()
			var got []string
			if err := json.Unmarshal(last["hub_features"], &got); err != nil {
				t.Fatalf("hub_features missing or invalid: %s (%v)", last["hub_features"], err)
			}
			if got == nil || !slices.Equal(got, tt.want) {
				t.Fatalf("hub_features = %v, want %v", got, tt.want)
			}
		})
	}
}

type heldHubHandoff struct {
	Host
	ready, release chan struct{}
}

func (h heldHubHandoff) Call(ctx context.Context, method string, params, out any) error {
	err := h.Host.Call(ctx, method, params, out)
	if method == devicewire.MethodConnected {
		close(h.ready)
		select {
		case <-h.release:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return err
}

func TestLiveHubFeaturesFollowAConcurrentHandoff(t *testing.T) {
	d, _, m, _ := dirsHub(t)
	node := connectDirsNode(t, m)
	hub := d.host()
	hub.reply.Configure = map[string]json.RawMessage{"hub_features": json.RawMessage(`["old"]`)}
	gate := heldHubHandoff{Host: hub, ready: make(chan struct{}), release: make(chan struct{})}
	d.opts.Hub = gate
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan bool, 1)
	go func() { done <- m.configureConnectedNode(ctx, m.peer, time.Now(), true) }()
	select {
	case <-gate.ready:
	case <-ctx.Done():
		t.Fatal("hub handoff was never requested")
	}
	started := make(chan struct{})
	live := make(chan error, 1)
	go func() {
		close(started)
		_, err := d.Call(ctx, devicewire.NodeCall{MachineID: m.cfg.ID, Method: nodeproto.MethodConfigure,
			Params: json.RawMessage(`{"hub_features":["new"]}`)})
		live <- err
	}()
	<-started
	select {
	case err := <-live:
		close(gate.release)
		<-done
		t.Fatalf("live configuration completed before the delayed handoff: %v", err)
	case <-time.After(40 * time.Millisecond):
		close(gate.release)
	}
	if !<-done {
		t.Fatal("node configure during the handshake failed")
	}
	if err := <-live; err != nil {
		t.Fatal(err)
	}
	node.mu.Lock()
	defer node.mu.Unlock()
	var got []string
	for _, call := range node.configure {
		got = append(got, string(call["hub_features"]))
	}
	want := []string{`["old"]`, `["new"]`}
	if !slices.Equal(got, want) {
		t.Fatalf("node received hub_features in order %v, want %v", got, want)
	}
}
