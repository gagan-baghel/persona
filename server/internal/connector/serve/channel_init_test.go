package serve

import (
	"context"
	"encoding/json"
	"io"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestInitializeAllowsChannelCallbacksDuringBuild(t *testing.T) {
	cases := []struct {
		name             string
		active           map[string][]string
		wantMethod       string
		wantContribution string
		call             func(ctx context.Context, ch channel.Hub) error
	}{
		{
			name: "status_with_active_channel",
			active: map[string][]string{
				"connectors": {"examplenotes"},
				"channel":    {"mychan"},
			},
			wantMethod:       channel.InPlugin(channel.MStatus),
			wantContribution: "mychan",
			call: func(ctx context.Context, ch channel.Hub) error {
				return ch.Status(ctx, channel.StatusParams{State: channel.StateConnected})
			},
		},
		{
			name: "receive_falls_back_to_connector_id",
			active: map[string][]string{
				"connectors": {"examplenotes"},
			},
			wantMethod:       channel.InPlugin(channel.MReceive),
			wantContribution: "examplenotes",
			call: func(ctx context.Context, ch channel.Hub) error {
				return ch.Receive(ctx, channel.Message{ID: "m1", Text: "hello"})
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()

			progR, hubW := io.Pipe()
			hubR, progW := io.Pipe()

			gotMethod := make(chan string, 1)
			gotContrib := make(chan string, 1)

			hub := rpc.New("h", hubW)
			hub.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
				var p struct {
					Contribution string `json:"contribution"`
				}
				_ = json.Unmarshal(params, &p)
				gotMethod <- method
				gotContrib <- p.Contribution
				return struct{}{}, nil
			}
			hubDone := make(chan error, 1)
			go func() {
				hubDone <- hub.Serve(ctx, hubR)
			}()

			progDone := make(chan error, 1)
			go func() {
				progDone <- MainWith(ctx, progR, progW, func(init Init, _ connector.Secrets) (connector.Connector, error) {
					if err := tc.call(ctx, init.Channel); err != nil {
						return nil, err
					}
					return notes{}, nil
				})
				_ = progW.Close()
			}()

			var res extension.InitializeResult
			err := hub.Call(ctx, extension.MInitialize, extension.InitializeParams{
				Protocol:  extension.Protocol,
				Extension: extension.ExtensionInfo{ID: "example-notes", Version: "1.0.0"},
				Active:    tc.active,
			}, &res)
			_ = hubW.Close()
			_ = progR.Close()
			if err != nil {
				t.Fatalf("initialize deadlocked or failed during channel callback: %v", err)
			}
			if method := <-gotMethod; method != tc.wantMethod {
				t.Fatalf("hub received method %q, want %q", method, tc.wantMethod)
			}
			if contrib := <-gotContrib; contrib != tc.wantContribution {
				t.Fatalf("hub received contribution %q, want %q", contrib, tc.wantContribution)
			}
			<-progDone
			<-hubDone
		})
	}
}
