package runtimebusy

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestRefusal(t *testing.T) {
	coded := func(code, data string) error {
		e := &rpc.Error{Code: code, Message: "x"}
		if data != "" {
			e.Data = json.RawMessage(data)
		}
		return fmt.Errorf("session.start: %w", e)
	}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"pool full", coded(proto.CodeAgyPoolFull, `{"delivered":"none","retryable":true}`), true},
		{"pool full without data", coded(proto.CodeAgyPoolFull, ""), true},
		{"upgrading", coded(proto.CodeAgyUpgrading, `{"delivered":"none","retryable":true}`), true},
		{"cold start", coded(proto.CodeAgyColdStartTimeout, `{"delivered":"none","retryable":true}`), true},
		{"other runtime, retryable and not delivered", coded("runtime_busy", `{"delivered":"none","retryable":true}`), true},
		{"other runtime named busy", coded("some_runtime_busy", `{"delivered":"none","retryable":true}`), true},
		{"agy mcp unavailable (receipt_unavailable)", coded(proto.CodeAgyMCPUnavailable, `{"delivered":"none","retryable":true,"reason":"receipt_unavailable"}`), false},
		{"agy mcp unavailable (google_unreachable)", coded(proto.CodeAgyMCPUnavailable, `{"delivered":"none","retryable":true,"reason":"google_unreachable"}`), false},
		{"non-busy retryable refusal (terminal_not_ready)", coded("terminal_not_ready", `{"delivered":"none","retryable":true}`), false},
		{"other runtime, retryable but delivery unknown", coded("runtime_busy", `{"delivered":"unknown","retryable":true}`), false},
		{"other runtime, not retryable", coded("runtime_busy", `{"delivered":"none","retryable":false}`), false},
		{"other runtime, no flags", coded("runtime_busy", ""), false},
		{"pool full that says it was delivered", coded(proto.CodeAgyPoolFull, `{"delivered":"yes","retryable":true}`), false},
		{"pool full that says not retryable", coded(proto.CodeAgyPoolFull, `{"delivered":"none","retryable":false}`), false},
		{"cancelled", coded("cancelled", `{"delivered":"none","retryable":true}`), false},
		{"incompatible", coded(proto.CodeAgyIncompatible, `{"delivered":"none"}`), false},
		{"uncoded", errors.New("agy_pool_full"), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, ok := Refusal(tc.err)
			if ok != tc.want || ok && code == "" || !ok && code != "" {
				t.Fatalf("Refusal(%v) = %q, %v; want ok %v", tc.err, code, ok, tc.want)
			}
		})
	}
}

func TestFullPool(t *testing.T) {
	pools := []proto.RuntimePool{{Runtime: "agy", Name: "shared", Launchers: []string{"agy"}, Limit: 2, Busy: 1, Waiting: 1}}
	if busy, limit, full := FullPool(pools, "agy"); !full || busy != 2 || limit != 2 {
		t.Fatalf("a full pool must hold its launcher back: %d/%d %v", busy, limit, full)
	}
	for _, launcher := range []string{"claude", ""} {
		if _, _, full := FullPool(pools, launcher); full {
			t.Fatalf("a pool must not hold back %q", launcher)
		}
	}
	pools[0].Waiting = 0
	if _, _, full := FullPool(pools, "agy"); full {
		t.Fatal("a pool with a free slot must admit")
	}
	if _, _, full := FullPool(nil, "agy"); full {
		t.Fatal("an older node reports no pools and must admit")
	}
}
