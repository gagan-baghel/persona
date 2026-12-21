package imessageport

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func init() {
	Provide(func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method != imessagewire.MethodChanges || string(params) != `{"id":"imessage","cursor":"17","keep":"contacts"}` {
			return nil, errors.New("unexpected reader request")
		}
		return nil, &ext.Error{Code: "no_permission", Message: "Full Disk Access required"}
	})
}

func TestLegacyReader(t *testing.T) {
	known := []string{imessagewire.ID}
	if Serve(moduleswitch.FromFeatures([]string{moduleswitch.Marker}, known)) != nil {
		t.Fatal("hub switched off Messages")
	}
	// Hubs predating module flags still use connector.* directly.
	call := Serve(moduleswitch.FromFeatures(nil, known))
	if call == nil {
		t.Fatal("missing built-in fallback")
	}
	out, err := call(t.Context(), "connector.changes", json.RawMessage(`{"id":"imessage","cursor":"17","keep":"contacts"}`))
	var failure *rpc.Error
	if out != nil || !errors.As(err, &failure) || failure.Code != proto.CodeNoPermission || failure.Message != "Full Disk Access required" {
		t.Fatalf("denial returned content or lost its RPC code: %v %v", out, err)
	}
}
