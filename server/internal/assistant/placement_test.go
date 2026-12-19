//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
)

func TestPlacementFixedAndFlexible(t *testing.T) {
	for _, policy := range []string{machineFixed, machineFlexible} {
		t.Run(policy, func(t *testing.T) {
			s, f, d := admissionHub(t)
			healthyIdle(d)
			busyOverloaded(d)
			task := admissionPlanTask("busy", policy)
			machine, _, err := s.startTaskAgent(context.Background(), task, false)
			if policy == machineFixed {
				if !isAdmissionDenied(err) || len(taskStartMachines(f)) != 0 || task.Placement.Recommendation != "idle" {
					t.Fatalf("fixed start: %v", err)
				}
				checkPlacementGolden(t, task.Placement, "v1 enforce busy ->  (assistant-tasks.admission_load) | busy assistant-tasks.admission_load | idle load=0.0625 free=10737418240")
				return
			}
			if err != nil || machine != "idle" {
				t.Fatalf("flexible start on %s: %v", machine, err)
			}
			defer task.admissionRelease()
			checkPlacementGolden(t, task.Placement, "v1 enforce busy -> idle (lowest_load) | busy assistant-tasks.admission_load | idle load=0.0625 free=10737418240")
		})
	}
}

type placementBusDevices struct {
	*resourceDevs
	got devicewire.NodeCall
}

func (d *placementBusDevices) Request(_ context.Context, method string, raw json.RawMessage) (any, bool, error) {
	if method != devicewire.MethodCall {
		return nil, false, nil
	}
	err := json.Unmarshal(raw, &d.got)
	return json.RawMessage(`{"session":{"session_id":"agent"}}`), true, err
}

func TestPlacementReportsClientStartsAndResumes(t *testing.T) {
	for _, tc := range []struct{ name, method, params string }{
		{"new", DeviceSessionStart, `{"cwd":"/work","launcher":"work"}`},
		{"resume", DeviceSessionStart, `{"resume_session_id":"agent","launcher":"work"}`},
		{"work", devicewire.MethodStartWorkSession, `{"launcher":"work","cwd":"/work"}`},
		{"backend", devicewire.MethodStartBackendSession, `{"launcher":"work","backend_workspace":{"use_id":"launch"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, d := admissionHub(t)
			busyOverloaded(d)
			store := &memStore{}
			s.setStore(func() Store { return store })
			devices := &placementBusDevices{resourceDevs: d}
			b := NewBusHub(BusOptions{Devices: devices})
			b.svc = s
			close(b.helloed)
			params := json.RawMessage(tc.params)
			request, _ := json.Marshal(devicewire.NodeCall{MachineID: "busy", Method: tc.method, Params: params})
			_, err := b.request(context.Background(), devicewire.MethodCall, request)
			if err != nil || devices.got.MachineID != "busy" || string(devices.got.Params) != string(params) || s.admission.machineClaims["busy"] != 0 {
				t.Fatalf("bind: %+v, %v", devices.got, err)
			}
			records, err := store.SettingsPrefix(context.Background(), "placement.")
			if err != nil || len(records) != 1 {
				t.Fatalf("got %d records, %v", len(records), err)
			}
			for _, raw := range records {
				var p placement
				if err := json.Unmarshal(raw, &p); err != nil {
					t.Fatal(err)
				}
				if p.SessionID != "agent" {
					t.Fatalf("session = %q", p.SessionID)
				}
				checkPlacementGolden(t, &p, "v1 report busy -> busy (requested_machine) | busy assistant-tasks.admission_load")
			}
		})
	}
}
