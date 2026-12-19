package node

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/iphoneport"
	"github.com/nwverse/persona/server/internal/proto"
)

// The iphone program answers the methods builtin.go routes to node/iphone and refuses any other.
func TestIPhoneBuiltinUnknownMethod(t *testing.T) {
	if _, err := callBuiltin(context.Background(), "iphone", "files", nil, nil); err == nil || !strings.Contains(err.Error(), "unknown method") {
		t.Fatalf("unknown method: %v", err)
	}
}

type fakeIPhoneBridge struct {
	reqs      []proto.IPhoneStatusRequest
	cancelled int
}

func (f *fakeIPhoneBridge) Status(_ context.Context, req proto.IPhoneStatusRequest) proto.IPhone {
	f.reqs = append(f.reqs, req)
	return proto.IPhone{Installed: true, Devices: []proto.IPhoneDevice{}}
}

func (*fakeIPhoneBridge) Call(context.Context, json.RawMessage) (*proto.IPhoneResult, error) {
	return &proto.IPhoneResult{}, nil
}

func (*fakeIPhoneBridge) Pair(context.Context, string, json.RawMessage) (proto.IPhone, error) {
	return proto.IPhone{}, nil
}

func (*fakeIPhoneBridge) Install(context.Context, json.RawMessage) (proto.IPhone, error) {
	return proto.IPhone{}, nil
}

func (f *fakeIPhoneBridge) Cancel() { f.cancelled++ }

func TestIPhoneBuiltinStatusForwardsFreshParam(t *testing.T) {
	fb := &fakeIPhoneBridge{}
	old := iphoneBridgeFor
	iphoneBridgeFor = func(moduleswitch.Set) iphoneport.Bridge { return fb }
	t.Cleanup(func() { iphoneBridgeFor = old })

	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		params json.RawMessage
		want   bool
	}{
		{"nil params", nil, false},
		{"empty object", json.RawMessage(`{}`), false},
		{"fresh false", json.RawMessage(`{"fresh":false}`), false},
		{"fresh true", json.RawMessage(`{"fresh":true}`), true},
	} {
		if _, err := callBuiltin(ctx, "iphone", "status", tc.params, nil); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := fb.reqs[len(fb.reqs)-1].Fresh; got != tc.want {
			t.Fatalf("%s: got Fresh=%v, want %v", tc.name, got, tc.want)
		}
	}

	if _, err := callBuiltin(ctx, "iphone", "cancel", nil, nil); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if fb.cancelled != 1 || fb.reqs[len(fb.reqs)-1].Fresh {
		t.Fatalf("cancel: cancelled=%d lastReq=%+v", fb.cancelled, fb.reqs[len(fb.reqs)-1])
	}
}
