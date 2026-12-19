package hub

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
)

// HUB-UI-STREAM-CURSOR (#2440) and HUB-UI-STREAM-TRANSPORT-PROOF (#6198).
// Interleave private deliveries with logged frames and replacement connections.
func TestHubUIStreamHistory(t *testing.T) {
	h := newTestHub(t)
	r := rand.New(rand.NewPCG(2440, 6198))
	var apps []*client
	connect := func(i, gen int) *client {
		c := &client{hub: h, role: roleFull, device: fmt.Sprint("device-", i), uiConnection: fmt.Sprintf("connection-%d-%d", i, gen), out: make(chan []byte, 4), urlFeatures: map[string]bool{extwire.FeatureUIStream: true}, uiManagers: map[string]bool{busAssistant: true}}
		addTestClient(h, c)
		return c
	}
	for i := range 8 {
		apps = append(apps, connect(i, 0))
	}
	var seq int64
	for step := range 72 {
		n := r.IntN(len(apps))
		c := apps[n]
		target := extwire.UITarget{Who: h.uiPrincipal(c), Envelope: json.RawMessage(fmt.Sprintf(`{"type":"extension_ui_stream","event_seq":123,"manager":"ignored","data":{"event_seq":%d}}`, step))}
		want := true
		switch step % 9 {
		case 0:
			h.broadcastRaw("saved_agent_searches", []byte(`{"type":"saved_agent_searches"}`))
			seq++
			for _, a := range apps {
				var msg struct {
					Seq int64 `json:"event_seq"`
				}
				if json.Unmarshal(<-a.out, &msg) != nil || msg.Seq != seq {
					t.Fatalf("wrong logged cursor %d", msg.Seq)
				}
			}
		case 1:
			target.Who.Hub += "x"
			want = false
		case 2:
			target.Who.Principal += "x"
			want = false
		case 3:
			c.urlFeatures[extwire.FeatureUIStream] = false
			want = false
		case 4:
			delete(c.uiManagers, busAssistant)
			want = false
		case 5:
			h.mu.Lock()
			delete(h.clients, c)
			h.forgetAudienceLocked(c)
			h.mu.Unlock()
			apps[n] = connect(n, step)
			want = false
		case 6:
			target.Envelope = []byte("null")
			want = false
		}
		raw, _ := json.Marshal(target)
		busEvents[extwire.EventUIStream](h, nil, raw)
		c.urlFeatures[extwire.FeatureUIStream] = true
		c.uiManagers[assistantwire.AssistantID] = true
		for i, a := range apps {
			select {
			case b := <-a.out:
				var msg struct {
					Manager string
					Seq     *int `json:"event_seq"`
					Data    struct {
						Seq int `json:"event_seq"`
					}
				}
				if !want || i != n || json.Unmarshal(b, &msg) != nil || msg.Manager != busAssistant || msg.Seq != nil || msg.Data.Seq != step {
					t.Fatalf("step %d unexpected frame %s", step, b)
				}
			default:
				if want && i == n {
					t.Fatalf("step %d lost target", step)
				}
			}
		}
		if h.events.seq != seq {
			t.Fatal("private frame advanced resume cursor")
		}
	}
}
