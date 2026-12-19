package callerror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestStartupDeliveryRestoresWriterRefusal(t *testing.T) {
	const legacy = "codex: thread example already has an active writer (-32600)"
	for _, err := range []error{
		fmt.Errorf("app-server startup: %w", errors.New(legacy)),
		&rpc.Error{Message: legacy},
		&rpc.Error{Code: "-32600", Message: "Thread already has an active writer"},
		&rpc.Error{Code: assistantwire.CodeCodexWriterBusy, Data: json.RawMessage(`{"reason":"conflict"}`)},
	} {
		got := WithStartupDelivery(err)
		var refusal *rpc.Error
		if !errors.As(got, &refusal) || refusal.Code != assistantwire.CodeCodexWriterBusy || Delivered(got) != "none" {
			t.Fatalf("missing writer refusal for %v: %v", err, got)
		}
		if WithStartupDelivery(got) != got {
			t.Fatal("a normalized refusal changed again")
		}
		if original, ok := err.(*rpc.Error); ok && len(original.Data) > 0 {
			var data map[string]string
			if json.Unmarshal(refusal.Data, &data) != nil || data["reason"] != "conflict" || Delivered(err) != "" {
				t.Fatal("normalization discarded metadata or modified the original error")
			}
		}
	}
}

func TestStartupDeliveryPreservesUncertainOrUnrelatedErrors(t *testing.T) {
	const legacy = "codex: thread example already has an active writer (-32600)"
	for _, err := range []error{
		errors.New("already has an active writer"),
		errors.New("codex: invalid request (-32600)"),
		errors.New("codex: thread example already has an active writer (-326000)"),
		fmt.Errorf("%s: %w", legacy, context.DeadlineExceeded),
		errors.Join(errors.New(legacy), rpc.ErrClosed),
		&rpc.Error{Code: "delivery_unknown", Message: legacy},
		&rpc.Error{Code: "internal", Message: legacy, Data: json.RawMessage(`{"delivered":"unknown"}`)},
		&rpc.Error{Code: assistantwire.CodeCodexWriterBusy, Data: json.RawMessage(`{"delivered":"yes"}`)},
		&rpc.Error{Code: assistantwire.CodeCodexWriterBusy, Data: json.RawMessage(`{`)},
	} {
		if got := WithStartupDelivery(err); got != err {
			t.Fatalf("rewrote uncertain error %v as %v", err, got)
		}
	}
}

func TestStartupDeliveryRestoresMissingLauncherEvidence(t *testing.T) {
	for _, code := range []string{proto.CodeClaudeMissing, proto.CodeLauncherMissing} {
		got := WithStartupDelivery(&rpc.Error{Code: code})
		var refusal *rpc.Error
		if !errors.As(got, &refusal) || refusal.Code != code || Delivered(got) != "none" {
			t.Fatalf("lost missing launcher refusal %q: %v", code, got)
		}
		unknown := &rpc.Error{Code: code, Data: json.RawMessage(`{"delivered":"unknown"}`)}
		if WithStartupDelivery(unknown) != unknown {
			t.Fatalf("overwrote explicit delivery evidence for %q", code)
		}
	}
}
