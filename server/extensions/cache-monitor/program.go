//persona:layer library
package cachemonitor

import (
	"context"
	"embed"
	"io"
	"os"
	"slices"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

//go:embed manifest.json
var Manifest []byte

//go:embed locales
var resources embed.FS

type monitor struct {
	machine wire.UsageMachineID
	granted bool
}

func Program() ext.Program {
	service := &monitor{}
	return ext.Program{ID: "cache-monitor", Version: "1.0.0", Manifest: Manifest,
		Init: func(_ context.Context, init *ext.Init, _ *ext.Hub) (map[string]any, error) {
			var config struct {
				Machine wire.UsageMachineID `json:"usage_machine"`
			}
			if err := init.Config(&config); err != nil {
				return nil, err
			}
			service.machine = config.Machine
			service.granted = slices.Contains(init.Granted.Hub, "machines.usage.read")
			return nil, nil
		},
		UI: map[string]ext.Page{
			PageID:     {Render: service.render, Action: service.action},
			OverviewID: {Render: service.render},
		},
	}
}

func Run(ctx context.Context, _ string) error {
	err := ext.Serve(ctx, os.Stdin, os.Stdout, Program())
	if err == io.EOF {
		return nil
	}
	return err
}

func (service *monitor) render(ctx context.Context, request *ext.UIRequest) (*wire.View, error) {
	if !service.granted {
		return view(request.UIParams, nil, "review_access"), nil
	}
	if service.machine == "" {
		return view(request.UIParams, nil, "choose_machine"), nil
	}
	snapshot, err := request.Hub.MachineUsageSnapshot(ctx, wire.MachineUsageParams{MachineID: service.machine})
	if err != nil {
		return view(request.UIParams, nil, "unavailable"), nil
	}
	return view(request.UIParams, &snapshot, ""), nil
}

func (service *monitor) action(ctx context.Context, request *ext.UIRequest) (*wire.ActionResult, error) {
	result, err := service.render(ctx, request)
	return &wire.ActionResult{View: result}, err
}
