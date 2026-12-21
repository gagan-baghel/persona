package node

import (
	"context"
	"errors"
	"fmt"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The preview.* methods (Node.handle, #8089); see handle_file.go. None reads the shared request fields: each RPC decodes
// its own request (preview_launch.go, preview.go).
const (
	methodPreviewServers = "preview.servers"
	methodPreviewStart   = "preview.start"
	methodPreviewOpen    = "preview.open"
)

// previewTerminal selects a host and opens the terminal for a validated launch entry.
func (n *Node) previewTerminal(ctx context.Context, kind, workspace, cwd, name string) (host.Launcher, *host.Created, error) {
	if n.isRuntimeWorkspace(workspace) {
		// A runtime's workspace (a Paseo session's workspace_id) has no terminal: the server runs in the terminal
		// engine's workspace that holds its folder, else in a new workspace there; never in one that only happens to be
		// first.
		if kind, workspace = n.launchSpaceHolding(ctx, cwd); workspace == "" {
			launch, created, err := n.launchSpace(ctx, "", cwd, name)
			switch {
			case errors.Is(err, errNoLauncher):
				return nil, nil, refusal(codePreviewNoTerminal, i18n.T(i18n.Default, "rpc-errors."+codePreviewNoTerminal), nil)
			case err != nil:
				return nil, nil, fmt.Errorf("could not open a terminal tab: %w", err)
			}
			return launch, created, nil
		}
	}
	var launch host.Launcher
	for _, h := range n.hosts.All() {
		if l, ok := h.(host.Launcher); ok && (kind == "" || h.Kind() == kind) {
			if _, has := n.spaceOf(h.Kind(), workspace); has {
				launch = l
				break
			}
		}
	}
	if launch == nil {
		return nil, nil, fmt.Errorf("workspace %s is not on a host that can open tabs", workspace)
	}
	created, err := launch.CreateSlot(ctx, workspace, cwd, tabLabel(name, n.tabLabels(ctx, launch, workspace)))
	if err != nil {
		return nil, nil, fmt.Errorf("could not open a terminal tab: %w", err)
	}
	return launch, created, nil
}

// codePreviewNoTerminal: a preview's server has nowhere to run, the machine enabling no terminal engine (its words
// are the hub's, in the request's language: rpc-errors.preview_no_terminal).
const codePreviewNoTerminal = "preview_no_terminal"

func (n *Node) refreshPreview(ctx context.Context, launch host.Launcher) {
	_ = n.refreshHosts(ctx, launch.(host.Host))
}
