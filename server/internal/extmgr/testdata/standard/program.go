//persona:layer testkit
package standard

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

//go:embed manifest.json
var Manifest []byte

func Run(ctx context.Context, version string) error {
	err := ext.Serve(ctx, os.Stdin, os.Stdout, ext.Program{
		ID: "fixture-standard", Version: version, Manifest: Manifest,
		UI: map[string]ext.Page{"home": {Render: func(ctx context.Context, request *ext.UIRequest) (*wire.View, error) {
			return render(ctx, request, version)
		}}},
	})
	if err == io.EOF {
		return nil
	}
	return err
}

func render(ctx context.Context, request *ext.UIRequest, version string) (*wire.View, error) {
	env := ext.Env()
	if env.HubToken != "" || os.Getenv("STANDARD_FIXTURE_PRIVATE") != "" {
		return nil, errors.New("inherited private manager environment")
	}
	var config struct {
		Label string `json:"label"`
	}
	if err := json.Unmarshal(env.Config, &config); err != nil {
		return nil, err
	}
	if request.State != "" {
		identity, err := request.Hub.StorageRequest(ctx)
		if err != nil {
			return nil, err
		}
		data, err := ext.StorageBytes([]byte(request.State))
		if err != nil {
			return nil, err
		}
		_, err = request.Hub.StorageTransaction(ctx, wire.StorageTransactionParams{RequestID: identity.RequestID,
			Operations: []wire.StorageOperation{{Kind: "put", Key: "state", Data: data}}})
		if err != nil {
			return nil, err
		}
	}
	entry, err := request.Hub.StorageGet(ctx, request.Values["key"])
	if err != nil {
		return nil, err
	}
	value, err := ext.StorageValue(entry.Data)
	if err != nil {
		return nil, err
	}
	return &wire.View{Title: version + ":" + config.Label, State: string(value), Fallback: env.Data}, nil
}
