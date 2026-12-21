// Package imessage serves the read-only Manager connector and its reader on the selected Mac.
//
//persona:layer application
package imessage

import (
	"context"
	"encoding/json"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
)

// NodeProgram speaks the standard node protocol. The host verifies the package,
// selects the target computer and owns the lease. No request chooses a home,
// database or executable.
func NodeProgram() ext.Program {
	return nodeProgram(runtime.GOOS, localReader)
}

func nodeProgram(goos string, open func() (*reader.Reader, error)) ext.Program {
	var r *reader.Reader
	return ext.Program{
		ID: reader.ID, Version: "1.0.0",
		Init: func(_ context.Context, init *ext.Init, _ *ext.Hub) (map[string]any, error) {
			if goos != "darwin" {
				return nil, ext.Unsupported("Messages requires macOS")
			}
			var cfg struct {
				Machines []string `json:"machines"`
			}
			if init.Info().ID != reader.ID || init.Config(&cfg) != nil || len(cfg.Machines) != 1 || strings.TrimSpace(cfg.Machines[0]) == "" {
				return nil, &ext.Error{Code: wire.ErrorCodePermissionDenied, Message: "Messages requires one selected Mac"}
			}
			if len(init.Secrets) != 0 || init.Granted.Secrets != nil || len(init.Granted.Network) != 0 || init.Granted.HubAPI || init.Hub.Token != "" {
				return nil, &ext.Error{Code: wire.ErrorCodePermissionDenied, Message: "Messages accepts no credentials or network access"}
			}
			var err error
			r, err = open()
			return nil, err
		},
		Namespaces: map[string]ext.Handler{
			"connector": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
				return read(ctx, r, "connector."+method, params, true)
			},
		},
	}
}

var localReader = sync.OnceValues(func() (*reader.Reader, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	// A packaged reader inherits the node's privacy attribution. When running
	// in the node itself, use the same launch and executable hints as before.
	via := os.Getenv("PERSONA_NODE_VIA")
	if via == "" {
		via = "launchd"
		if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_CLIENT") != "" {
			via = "ssh"
		}
	}
	exe := os.Getenv("PERSONA_NODE_PRIVACY_PROGRAM")
	if exe == "" {
		exe, _ = os.Executable()
	}
	return reader.New(home, "", via, exe), nil
})

// ServeLocal keeps the built-in path for direct connector.* and plugin.node.call.
func ServeLocal(ctx context.Context, method string, params json.RawMessage) (any, error) {
	if runtime.GOOS != "darwin" {
		return ServeReader(ctx, nil, method, params)
	}
	r, err := localReader()
	if err != nil {
		return nil, err
	}
	return ServeReader(ctx, r, method, params)
}
