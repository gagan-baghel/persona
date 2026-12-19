package nodeproto

// PaneHomeSpace: the node keeps the computer's home space, the one workspace on its own classic herdr server for the
// user's own shells (docs/integrations/terminal.md "Home space"): it answers MethodPanesHome, marks that workspace
// role "home" in panes.list and says home_space in the classic herdr host's abilities. A node without it answers
// panes.home as an unknown method, so the hub answers a home request to it 409 node_outdated instead.
const PaneHomeSpace = "pane_home_space"

// MethodPanesHome opens a shell in the home space, making the space on first use (PanesHomeRequest → the same answer
// as panes.new: pane, terminal, tab_id).
const MethodPanesHome = "panes.home"

// PanesHomeRequest is panes.home's params. Reuse answers with the home space's newest plain shell tab when it has one
// (a new tab when it has none); without it the node always opens a new shell tab. Cwd is the folder that new tab
// starts in ("" the home folder), checked as panes.new checks its cwd; a reused tab keeps its own.
type PanesHomeRequest struct {
	Reuse bool   `json:"reuse"`
	Cwd   string `json:"cwd"`
}

func init() { Announced = append(Announced, PaneHomeSpace) }
