package bus

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestManagerStatusReporter(t *testing.T) {
	for _, tc := range []struct {
		name string
		live bool
	}{{"supporting hub", true}, {"old hub", false}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var wire bytes.Buffer
				client := &Client{}
				caps := []string{assistantwire.CapabilityConfigOwn}
				modules := []string{"modules", "module.test"}
				reporter := NewManagerStatusReporter(client, func() ([]string, []string) { return caps, modules })
				readStatus := func(want assistantwire.ManagerStatus) {
					t.Helper()
					var event struct {
						Event  string
						Params assistantwire.ManagerStatus
					}
					if err := json.Unmarshal(wire.Bytes(), &event); err != nil {
						t.Fatalf("read live status: %v, wire %q", err, wire.Bytes())
					}
					if event.Event != assistantwire.EventManagerStatus || event.Params.PendingRestart != want.PendingRestart ||
						!slices.Equal(event.Params.Capabilities, want.Capabilities) || !slices.Equal(event.Params.ModuleFeatures, want.ModuleFeatures) ||
						(event.Params.Capabilities == nil) != (want.Capabilities == nil) || (event.Params.ModuleFeatures == nil) != (want.ModuleFeatures == nil) {
						t.Fatalf("event = %+v, want %s %+v", event, assistantwire.EventManagerStatus, want)
					}
					wire.Reset()
				}
				expectHello := func(pending bool) {
					t.Helper()
					got := reporter.Hello()
					if got.PendingRestart != pending || !slices.Equal(got.ModuleFeatures, modules) || !slices.Equal(got.Capabilities, caps) {
						t.Fatalf("hello = %+v, want pending_restart %t, features %v and capabilities %v", got, pending, modules, caps)
					}
				}

				expectHello(false)
				modules = []string{"modules"}
				reporter.Publish()
				reporter.SetPendingRestart(true) // effective changes while the hello is still in flight
				reporter.AfterHello(t.Context(), tc.live)
				client.setPeer(rpc.New("manager", &wire))
				synctest.Wait()
				if tc.live {
					readStatus(assistantwire.ManagerStatus{PendingRestart: true, Capabilities: caps, ModuleFeatures: modules})
				} else {
					readStatus(assistantwire.ManagerStatus{PendingRestart: true})
				}

				reporter.Publish()
				if wire.Len() != 0 {
					t.Fatalf("sent unchanged status: %s", wire.Bytes())
				}
				caps = []string{assistantwire.CapabilityConfigOwn, assistantwire.CapabilityFeedTail}
				reporter.Publish()
				if tc.live {
					readStatus(assistantwire.ManagerStatus{PendingRestart: true, Capabilities: caps, ModuleFeatures: modules})
				}

				caps = nil
				modules = nil
				reporter.Publish()
				if tc.live {
					readStatus(assistantwire.ManagerStatus{PendingRestart: true, Capabilities: []string{}, ModuleFeatures: []string{}})
				} else if wire.Len() != 0 {
					t.Fatalf("sent live lists to an older hub: %s", wire.Bytes())
				}
				reporter.SetPendingRestart(false)
				if tc.live {
					readStatus(assistantwire.ManagerStatus{Capabilities: []string{}, ModuleFeatures: []string{}})
				} else {
					readStatus(assistantwire.ManagerStatus{})
				}

				client.setPeer(nil)
				caps = []string{assistantwire.CapabilityConfigOwn, assistantwire.CapabilityFeedTail}
				modules = []string{"modules", "module.after-reconnect"}
				reporter.Publish()
				expectHello(false)
				reporter.AfterHello(t.Context(), tc.live)
				client.setPeer(rpc.New("manager", &wire))
				synctest.Wait()
				if tc.live {
					readStatus(assistantwire.ManagerStatus{Capabilities: caps, ModuleFeatures: modules})
				} else if wire.Len() != 0 {
					t.Fatalf("sent unsolicited status after reconnecting to an older hub: %s", wire.Bytes())
				}
			})
		})
	}
}
