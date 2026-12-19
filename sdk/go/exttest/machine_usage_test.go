package exttest_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestMachineUsageFromSDK(t *testing.T) {
	manifest := []byte(strings.Replace(string(connectorManifest), `"permissions": {"hub": ["kb.read"]}`, `"permissions": {"hub": ["machines.usage.read"]},
	  "configuration": {"type":"object","properties":{"usage_machine":{"type":"string","format":"machine"}}}`, 1))
	for _, test := range []struct {
		machine wire.UsageMachineID
		legacy  bool
	}{{"here", false}, {"away", false}, {"here", true}} {
		chat := &exampleChat{}
		host := exttest.StartWith(t, manifest, exttest.Serve(t, chat.program()), func(init *wire.InitializeParams) {
			init.Config = json.RawMessage(`{"usage_machine":"here"}`)
			if test.legacy {
				init.Granted = wire.Permissions{HubAPI: true}
			}
		})
		host.Answer("machines.usage_snapshot", func(json.RawMessage) (any, error) {
			return wire.MachineUsageSnapshot{AsOf: time.Now().UTC(), Entries: []wire.MachineUsageEntry{}}, nil
		})
		result, err := chat.hub.MachineUsageSnapshot(t.Context(), wire.MachineUsageParams{MachineID: test.machine})
		if test.legacy || test.machine != "here" {
			var failure *ext.Error
			if !errors.As(err, &failure) || failure.Code != wire.ErrorCodePermissionDenied {
				t.Fatalf("unauthorized read: %+v, %v", result, err)
			}
		} else if err != nil || result.Entries == nil || result.AsOf.IsZero() || result.Truncated {
			t.Fatalf("empty snapshot: %+v, %v", result, err)
		}
	}
}
