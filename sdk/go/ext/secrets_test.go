package ext

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestSecretsCallbacks(t *testing.T) {
	stamp := time.Now().UTC()
	const key = "vault_key"
	secrets := scriptedHub(t, func(method string, params json.RawMessage) (any, *Error) {
		if wire.ValidateJSON(wire.Calls[method].Params, params) != nil {
			return nil, &Error{Code: "invalid_params"}
		}
		var input wire.SecretsPutParams
		if json.Unmarshal(params, &input) != nil || method != "secrets.list" && input.Key != key {
			return nil, &Error{Code: "permission_denied"}
		}
		switch method {
		case "secrets.put":
			if input.IfAbsent && input.Value == "candidate" || !input.IfAbsent && input.Value == "replacement" {
				return wire.SecretsPutResult{Created: false, UpdatedAt: stamp}, nil
			}
		case "secrets.get":
			return wire.SecretsGetResult{Exists: true, Value: "winner", UpdatedAt: stamp}, nil
		case "secrets.list":
			return wire.SecretsListResult{Keys: []wire.SecretsKeyInfo{{Key: key, UpdatedAt: stamp}}}, nil
		case "secrets.delete":
			return wire.SecretsDeleteResult{Deleted: true}, nil
		}
		return nil, &Error{Code: "unexpected_call"}
	}).Secrets()
	ctx := t.Context()
	if result, err := secrets.PutIfAbsent(ctx, key, "candidate"); err != nil || result.Created || !result.UpdatedAt.Equal(stamp) {
		t.Fatal("conditional write", err)
	}
	if entry, err := secrets.Get(ctx, key); err != nil || !entry.Exists || entry.Value != "winner" {
		t.Fatal("read winner", err)
	}
	if result, err := secrets.Put(ctx, key, "replacement"); err != nil || result.Created {
		t.Fatal("replace", err)
	}
	if result, err := secrets.List(ctx); err != nil || len(result.Keys) != 1 || result.Keys[0].Key != key || !result.Keys[0].UpdatedAt.Equal(stamp) {
		t.Fatal("list metadata", err)
	}
	if result, err := secrets.Delete(ctx, key); err != nil || !result.Deleted {
		t.Fatal("delete", err)
	}
	var denied *Error
	if _, err := secrets.Get(ctx, "other"); !errors.As(err, &denied) || denied.Code != "permission_denied" {
		t.Fatal("lost host error", err)
	}
}
