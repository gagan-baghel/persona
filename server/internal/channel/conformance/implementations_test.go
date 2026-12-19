package conformance_test

// Persona never sends for the user twice (P4): every program side of the channel protocol in this repository is held
// to Check, and every send it answers that carries an idempotency key reaches the service behind it once per key,
// however often the hub asks (a retry after a timeout, a restart, two at once). A new implementation is one row of
// implementations.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/channel/conformance"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/extension"
	pconf "github.com/nwverse/persona/server/internal/extension/conformance"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// implementation is one program side of the channel protocol: start runs a fresh copy of a program built on it, and
// keyed are the keyed sends (keyedSends) it answers. Every implementation answers channel.send, keyed by its ref.
type implementation struct {
	name  string
	start func(t *testing.T) program
	keyed []string
}

// implementations is every program side of the channel protocol in this repository.
var implementations = []implementation{
	// The Go library a connector program that is also a channel is built on (docs/extensions/channels.md).
	{name: "connector/serve", start: startServeProgram, keyed: []string{methodChannelSend, methodActionsDo, methodOutboundSend}},
}

// program is one running copy: its manifest (it contributes one channel and one connector), the pipes to it, what
// initialize tells it, and the sends its service was asked to make.
type program struct {
	manifest *extension.Manifest
	run      pconf.Run
	init     extension.InitializeParams
	sent     *serviceSends
}

// serviceSends counts what reached the service, by what the service can tell a send by ("channel.send <ref>").
type serviceSends struct {
	mu sync.Mutex
	n  map[string]int
}

func (s *serviceSends) add(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n == nil {
		s.n = map[string]int{}
	}
	s.n[what]++
}

func (s *serviceSends) count(what string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n[what]
}

const (
	methodChannelSend  = "channel.send"
	methodActionsDo    = "connector.actions.do"
	methodOutboundSend = "connector.outbound.send"
)

// keyedSend is how the hub asks for one keyed send: the params of a send with key (to the program's channel or
// connector), what the service sees of it, and whether an answer says it went out.
type keyedSend struct {
	params func(t *testing.T, p program, key string) any
	seen   func(key string) string
	went   func(raw json.RawMessage) error
}

var keyedSends = map[string]keyedSend{
	methodChannelSend: {
		params: func(_ *testing.T, p program, key string) any {
			return channel.SendParams{Contribution: p.manifest.Channels()[0].ID, Ref: key, Text: "hello", Kind: channel.OutNote}
		},
		seen: func(key string) string { return "channel.send " + key },
		went: func(json.RawMessage) error { return nil }, // an error is the call's
	},
	methodActionsDo: {
		params: func(t *testing.T, p program, key string) any {
			args, _ := json.Marshal(map[string]string{"text": key})
			return targeted(t, p, serve.DoParams{Name: "example_send", Args: args, RequestID: key})
		},
		seen: func(key string) string { return "actions.do " + key },
		went: func(json.RawMessage) error { return nil },
	},
	methodOutboundSend: {
		params: func(t *testing.T, p program, key string) any {
			return targeted(t, p, serve.OutboundSendParams{RequestKey: key, OptionKey: "bot", Channel: "example", Target: "chat-1", Text: "hello"})
		},
		seen: func(key string) string { return "outbound.send " + key },
		went: func(raw json.RawMessage) error {
			var res serve.OutboundSendResult
			if err := json.Unmarshal(raw, &res); err != nil {
				return err
			}
			if res.Outcome != connector.OutboundOutcomeSent && res.Outcome != connector.OutboundOutcomeAlreadyDelivered {
				return fmt.Errorf("outcome %q, want sent or already_delivered", res.Outcome)
			}
			return nil
		},
	},
}

// targeted is params addressed to the program's connector, as the hub sends a connector call under the plugin protocol.
func targeted(t *testing.T, p program, params any) any {
	t.Helper()
	var items []extension.ConnectorItem
	if err := json.Unmarshal(p.manifest.Contributes["connectors"], &items); err != nil || len(items) != 1 {
		t.Fatalf("the program's connectors: %v %v", items, err)
	}
	out, err := extension.Targeted(params, items[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Each implementation answers the channel protocol as Check holds every channel to, and the ref Check sends twice
// reaches its service once.
func TestEveryChannelImplementationHoldsToTheProtocol(t *testing.T) {
	for _, im := range implementations {
		t.Run(im.name, func(t *testing.T) {
			p := im.start(t)
			conformance.Check(t, p.manifest, p.run, p.init)
			for _, c := range p.manifest.Channels() {
				if n := p.sent.count("channel.send conformance-1"); n != 1 {
					t.Errorf("%s: the ref sent twice reached the service %d times, want once", c.ID, n)
				}
			}
		})
	}
}

// Each keyed send an implementation answers goes out once per key: asked three times at once and once more after, the
// service sends it once and every answer says it went; another key is another send.
func TestEveryKeyedSendGoesOutOncePerKey(t *testing.T) {
	for _, im := range implementations {
		if !slices.Contains(im.keyed, methodChannelSend) {
			t.Errorf("%s: every channel implementation answers channel.send keyed by its ref: list it in keyed", im.name)
		}
		for _, method := range im.keyed {
			ks, ok := keyedSends[method]
			if !ok {
				t.Errorf("%s: %s has no entry in keyedSends: say how the hub asks for it", im.name, method)
				continue
			}
			t.Run(im.name+"/"+method, func(t *testing.T) {
				p := im.start(t)
				hub := openHub(t, p)
				call := func(key string) error {
					var raw json.RawMessage
					if err := hub.Call(context.Background(), method, ks.params(t, p, key), &raw); err != nil {
						return err
					}
					return ks.went(raw)
				}
				var wg sync.WaitGroup
				errs := make(chan error, 3)
				for range 3 {
					wg.Go(func() { errs <- call("key-1") })
				}
				wg.Wait()
				close(errs)
				for err := range errs {
					if err != nil {
						t.Errorf("asked at once: %v", err)
					}
				}
				if err := call("key-1"); err != nil {
					t.Errorf("asked again later: %v", err)
				}
				if err := call("key-2"); err != nil {
					t.Errorf("another key: %v", err)
				}
				if n := p.sent.count(ks.seen("key-1")); n != 1 {
					t.Errorf("one key asked four times reached the service %d times, want once", n)
				}
				if n := p.sent.count(ks.seen("key-2")); n != 1 {
					t.Errorf("another key reached the service %d times, want once", n)
				}
			})
		}
	}
}

// openHub opens p under the plugin protocol as the hub does, answering whatever p asks of the hub.
func openHub(t *testing.T, p program) *rpc.Peer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	hub := rpc.New("h", p.run.ToProgram)
	hub.OnRequest = func(context.Context, string, json.RawMessage) (any, error) { return struct{}{}, nil }
	go func() { _ = hub.Serve(ctx, p.run.FromProgram) }()
	t.Cleanup(func() { _ = p.run.ToProgram.Close() })
	init := p.init
	init.Protocol = extension.Protocol
	init.Extension.ID, init.Extension.Version = p.manifest.ID, p.manifest.Version
	var res extension.InitializeResult
	if err := hub.Call(ctx, extension.MInitialize, init, &res); err != nil {
		t.Fatalf("initialize: %v", err)
	}
	return hub
}

// exampleManifest is a program contributing one connector that writes (actions, outbound_send) and one channel.
const exampleManifest = `{"manifest_version": 1, "id": "example-chat", "name": "Example Chat", "version": "1.0.0",
	"engines": {"plugin_protocol": 1}, "runtime": {"command": "bin/example-chat"}, "activation_events": ["on_startup"],
	"contributes": {
		"connectors": [{"id": "examplechat", "name": "Example Chat", "capabilities": ["status", "actions", "outbound_send"]}],
		"channel": [{"id": "examplechat", "name": "Example Chat", "kind": "im",
			"capabilities": {"format": "plain", "max_text": 4000, "asks": "text", "push": true, "typing": true}}]}}`

// startServeProgram runs a connector program built on connector/serve whose connector is also a channel, in this
// process over pipes. Its service sends each time it is asked: what keeps a key to one send is the library's.
func startServeProgram(t *testing.T) program {
	t.Helper()
	m, err := extension.Parse([]byte(exampleManifest))
	if err != nil {
		t.Fatal(err)
	}
	sent := &serviceSends{}
	progR, hubW := io.Pipe()
	hubR, progW := io.Pipe()
	exited := make(chan error, 1)
	go func() {
		exited <- serve.MainWith(context.Background(), progR, progW, func(serve.Init, connector.Secrets) (connector.Connector, error) {
			return exampleService{sent: sent}, nil
		})
		_ = progW.Close()
	}()
	t.Cleanup(func() { _ = hubW.Close(); _ = progR.Close(); _ = hubR.Close() })
	return program{manifest: m, run: pconf.Run{ToProgram: hubW, FromProgram: hubR, Exited: exited},
		init: extension.InitializeParams{Active: map[string][]string{"connectors": {"examplechat"}, "channel": {"examplechat"}}}, sent: sent}
}

// exampleService is a connector and channel whose every send reaches the service: it counts them.
type exampleService struct{ sent *serviceSends }

func (exampleService) ID() string   { return "examplechat" }
func (exampleService) Name() string { return "Example Chat" }
func (exampleService) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus, connector.CapActions, connector.CapOutboundSend}}
}
func (exampleService) Status(context.Context) connector.Status {
	return connector.Status{State: connector.StateOK}
}

func (exampleService) Actions() []proto.Tool {
	return []proto.Tool{{Name: "example_send", Description: "Send a message.", InputSchema: json.RawMessage(`{"type":"object"}`)}}
}

func (exampleService) Describe(context.Context, string, json.RawMessage) (connector.Action, string, error) {
	return connector.Action{Name: "Send"}, "Send a message", nil
}

func (s exampleService) Do(_ context.Context, _ string, args json.RawMessage) (string, error) {
	var a struct{ Text string }
	_ = json.Unmarshal(args, &a)
	s.sent.add("actions.do " + a.Text)
	return "sent", nil
}

func (exampleService) PrepareOutbound(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
	return connector.OutboundPrepareResult{}, nil
}

func (s exampleService) SendOutbound(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
	s.sent.add("outbound.send " + req.RequestKey)
	return connector.OutboundSendResult{Outcome: connector.OutboundOutcomeSent, MessageRef: "msg-" + req.RequestKey}, nil
}

func (s exampleService) Send(_ context.Context, p channel.SendParams) (channel.SendResult, error) {
	s.sent.add("channel.send " + p.Ref)
	return channel.SendResult{MessageID: "msg-" + p.Ref}, nil
}

func (exampleService) Typing(context.Context, bool) error { return nil }
