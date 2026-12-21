package ext

import (
	"context"

	"github.com/nwverse/persona/sdk/go/wire"
)

type Secrets struct {
	hub *Hub
}

func (hub *Hub) Secrets() Secrets {
	return Secrets{hub: hub}
}

func (secrets Secrets) Get(ctx context.Context, key string) (wire.SecretsGetResult, error) {
	return callHub[wire.SecretsGetResult](ctx, secrets.hub, "secrets.get", wire.SecretsKeyParams{Key: key})
}

func (secrets Secrets) Put(ctx context.Context, key, value string) (wire.SecretsPutResult, error) {
	return callHub[wire.SecretsPutResult](ctx, secrets.hub, "secrets.put", wire.SecretsPutParams{Key: key, Value: value})
}

func (secrets Secrets) PutIfAbsent(ctx context.Context, key, value string) (wire.SecretsPutResult, error) {
	return callHub[wire.SecretsPutResult](ctx, secrets.hub, "secrets.put", wire.SecretsPutParams{Key: key, Value: value, IfAbsent: true})
}

func (secrets Secrets) Delete(ctx context.Context, key string) (wire.SecretsDeleteResult, error) {
	return callHub[wire.SecretsDeleteResult](ctx, secrets.hub, "secrets.delete", wire.SecretsKeyParams{Key: key})
}

func (secrets Secrets) List(ctx context.Context) (wire.SecretsListResult, error) {
	return callHub[wire.SecretsListResult](ctx, secrets.hub, "secrets.list", wire.SecretsListParams{})
}
