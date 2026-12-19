package proto

import "github.com/nwverse/persona/server/internal/nodeproto"

// FeaturePaneHomeSpace advertises POST /api/v1/machines/{mid}/panes with home (and reuse): a shell in the computer's
// home space, the workspace the node keeps on its own classic herdr server for the user's own shells, made on first use
// in the home folder; and the listing's workspaces[].role "home" and abilities.home_space, which say where it is and
// which computers keep one (docs/integrations/terminal.md "Home space"). The hub answers a node without the
// pane_home_space capability 409 node_outdated.
const FeaturePaneHomeSpace = nodeproto.PaneHomeSpace

func init() { Features = append(Features, FeaturePaneHomeSpace) }
