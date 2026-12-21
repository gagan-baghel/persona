package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/devicelist"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

type fleetTurnHub struct {
	reads     atomic.Int32
	liveReads atomic.Int32
}

var _ assistant.Hub = (*fleetTurnHub)(nil)

func (*fleetTurnHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{}, nil
}

func (*fleetTurnHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (*fleetTurnHub) CredentialRevoked(context.Context, string) (bool, error) {
	return false, nil
}

func (*fleetTurnHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{OK: true}, nil
}

func (*fleetTurnHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

func (*fleetTurnHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}

func (*fleetTurnHub) Tell(string, any) error { return nil }

func (*fleetTurnHub) Broadcast(context.Context, assistant.Broadcast) {}

func (h *fleetTurnHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	if call.Method == assistant.DeviceDevicesList {
		h.reads.Add(1)
		if _, cached := devicelist.LiveContext(ctx); !cached {
			h.liveReads.Add(1)
		}
		return json.RawMessage(`{"devices":[{"id":"box","online":true}]}`), nil
	}
	return json.RawMessage(`{}`), nil
}

func TestFleetSessionListsReuseDeviceInventory(t *testing.T) {
	for _, variant := range []struct {
		name     string
		launcher bool
	}{
		{name: "persisted shell launcher", launcher: true},
		{name: "missing shell settings"},
	} {
		t.Run(variant.name, func(t *testing.T) {
			const launcher = "shell-claude"
			st := &platformtest.MemStore{}
			if variant.launcher {
				seen := map[string][]proto.Launcher{"box": {{Name: launcher, BaseURL: "https://gateway.example.com"}}}
				if err := st.PutSetting(t.Context(), models.LaunchersZshrcKey, seen); err != nil {
					t.Fatal(err)
				}
			}
			h := &fleetTurnHub{}
			s := assistant.New(assistant.Options{
				Hub: h, Devices: devices.New(devices.Options{}),
				Store: func() assistant.Store { return st },
			})
			rows := make([]proto.Session, 8)
			for i := range rows {
				rows[i] = proto.Session{
					SessionID: fmt.Sprintf("worker-%d", i), Launcher: launcher, Model: "claude-sonnet",
					Status: proto.StatusDone, LastText: "Finished", UpdatedAt: time.Now(),
				}
			}
			publish := func() {
				t.Helper()
				raw, err := json.Marshal(map[string][]proto.Session{"sessions": rows})
				if err != nil {
					t.Fatal(err)
				}
				if s.NodeEvent("box", "sessions.changed", raw) {
					t.Fatal("manager did not consume the session list")
				}
			}
			for i := range 3 {
				if i > 0 {
					// Invalidate the inventory without altering the listed machine's previous rows.
					s.NodeDetached("other-box")
				}
				publish()
			}
			if got := h.reads.Load(); got != 1 {
				t.Fatalf("devices.list reads after repeated lists = %d, want 1", got)
			}

			rows[0].UpdatedAt = time.Now()
			rows[0].TurnError = "HTTP 429 Retry-After: 45"
			rows[0].TurnErrorCode = proto.TurnErrorRateLimited
			publish()
			if got := h.reads.Load(); got != 2 {
				t.Fatalf("devices.list reads after a changed turn = %d, want 2", got)
			}
			if got := h.liveReads.Load(); got != 0 {
				t.Fatalf("devices.list reads bypassing the cache = %d, want 0", got)
			}
		})
	}
}
