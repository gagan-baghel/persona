package proto

import "github.com/nwverse/persona/server/internal/wireids"

// PaneTabID identifies a terminal tab on the wire. IDs are host-local and opaque.
type PaneTabID string

// String returns the tab ID as it is on the wire.
func (id PaneTabID) String() string { return string(id) }

// PaneWorkspaceID identifies a terminal workspace on the wire. IDs are host-local and opaque.
type PaneWorkspaceID string

// String returns the workspace ID as it is on the wire.
func (id PaneWorkspaceID) String() string { return string(id) }

// WorktreePresetID identifies a worktree preset on the wire.
type WorktreePresetID string

// String returns the preset ID as it is on the wire.
func (id WorktreePresetID) String() string { return string(id) }

// PaneHostID identifies a terminal host in a worktree deletion preview on the wire.
type PaneHostID string

// String returns the host ID as it is on the wire.
func (id PaneHostID) String() string { return string(id) }

// WorktreeInstanceID identifies a runtime worktree instance in a deletion preview on the wire.
type WorktreeInstanceID string

// String returns the instance ID as it is on the wire.
func (id WorktreeInstanceID) String() string { return string(id) }

// PaneHostKind classifies a terminal host. A value this side does not know keeps its raw string on JSON round-trips
// and is not Valid.
type PaneHostKind string

const (
	PaneHostKindHerdr     PaneHostKind = "herdr"
	PaneHostKindOrca      PaneHostKind = "orca"
	PaneHostKindHerdrCore PaneHostKind = "herdr-core"
	PaneHostKindBotmux    PaneHostKind = "botmux"
	PaneHostKindTern      PaneHostKind = "tern"
	PaneHostKindRex       PaneHostKind = "rex"
	PaneHostKindTmux      PaneHostKind = "tmux"
)

// PaneHostKinds lists every known PaneHostKind, in order.
var PaneHostKinds = []PaneHostKind{
	PaneHostKindHerdr,
	PaneHostKindOrca,
	PaneHostKindHerdrCore,
	PaneHostKindBotmux,
	PaneHostKindTern,
	PaneHostKindRex,
	PaneHostKindTmux,
}

// Valid reports whether kind is one of PaneHostKinds.
func (kind PaneHostKind) Valid() bool {
	switch kind {
	case PaneHostKindHerdr, PaneHostKindOrca, PaneHostKindHerdrCore, PaneHostKindBotmux,
		PaneHostKindTern, PaneHostKindRex, PaneHostKindTmux:
		return true
	default:
		return false
	}
}

// PaneItemStatus is the host-reported state of an agent in a pane. A value this side does not know keeps its raw
// string on JSON round-trips and is not Valid.
type PaneItemStatus string

const (
	PaneItemStatusIdle        PaneItemStatus = "idle"
	PaneItemStatusWorking     PaneItemStatus = "working"
	PaneItemStatusBlocked     PaneItemStatus = "blocked"
	PaneItemStatusDone        PaneItemStatus = "done"
	PaneItemStatusUnknown     PaneItemStatus = "unknown"
	PaneItemStatusOffline     PaneItemStatus = "offline"
	PaneItemStatusInterrupted PaneItemStatus = "interrupted"
)

// PaneItemStatuses lists every known PaneItemStatus, in order.
var PaneItemStatuses = []PaneItemStatus{
	PaneItemStatusIdle,
	PaneItemStatusWorking,
	PaneItemStatusBlocked,
	PaneItemStatusDone,
	PaneItemStatusUnknown,
	PaneItemStatusOffline,
	PaneItemStatusInterrupted,
}

// Valid reports whether status is one of PaneItemStatuses.
func (status PaneItemStatus) Valid() bool {
	switch status {
	case PaneItemStatusIdle, PaneItemStatusWorking, PaneItemStatusBlocked, PaneItemStatusDone,
		PaneItemStatusUnknown, PaneItemStatusOffline, PaneItemStatusInterrupted:
		return true
	default:
		return false
	}
}

// PaneSpaceRole is what the node keeps a workspace for, when it is more than an ordinary one: "" (left out on the wire)
// for an ordinary workspace, PaneSpaceRoleHome for the computer's home space, the one workspace on the computer's own
// classic herdr server that keeps the user's own shells (docs/integrations/terminal.md "Home space"). The node decides
// it; clients read it and never match a label. A value this side does not know keeps its raw string on JSON round-trips
// and is not Valid: a client treats such a workspace as an ordinary one.
type PaneSpaceRole string

const (
	PaneSpaceRoleHome PaneSpaceRole = "home"
)

// PaneSpaceRoles lists every known PaneSpaceRole but the empty one, in order.
var PaneSpaceRoles = []PaneSpaceRole{
	PaneSpaceRoleHome,
}

// Valid reports whether role is one of PaneSpaceRoles.
func (role PaneSpaceRole) Valid() bool {
	switch role {
	case PaneSpaceRoleHome:
		return true
	default:
		return false
	}
}

// WorktreeDeletePreviewKind classifies the owner that handles a worktree deletion preview. A value this side does not
// know keeps its raw string on JSON round-trips and is not Valid.
type WorktreeDeletePreviewKind string

const (
	WorktreeDeletePreviewKindHerdr  WorktreeDeletePreviewKind = "herdr"
	WorktreeDeletePreviewKindOrca   WorktreeDeletePreviewKind = "orca"
	WorktreeDeletePreviewKindPaseo  WorktreeDeletePreviewKind = "paseo"
	WorktreeDeletePreviewKindCindy  WorktreeDeletePreviewKind = "cindy"
	WorktreeDeletePreviewKindT3Code WorktreeDeletePreviewKind = "t3code"
)

// WorktreeDeletePreviewKinds lists every known WorktreeDeletePreviewKind, in order.
var WorktreeDeletePreviewKinds = []WorktreeDeletePreviewKind{
	WorktreeDeletePreviewKindHerdr,
	WorktreeDeletePreviewKindOrca,
	WorktreeDeletePreviewKindPaseo,
	WorktreeDeletePreviewKindCindy,
	WorktreeDeletePreviewKindT3Code,
}

// Valid reports whether kind is one of WorktreeDeletePreviewKinds.
func (kind WorktreeDeletePreviewKind) Valid() bool {
	switch kind {
	case WorktreeDeletePreviewKindHerdr, WorktreeDeletePreviewKindOrca, WorktreeDeletePreviewKindPaseo,
		WorktreeDeletePreviewKindCindy, WorktreeDeletePreviewKindT3Code:
		return true
	default:
		return false
	}
}

// WorktreeDeleteResultState is the observed state of a worktree deletion. A value this side does not know keeps its
// raw string on JSON round-trips and is not Valid.
type WorktreeDeleteResultState string

const (
	WorktreeDeleteResultStateUnknown        WorktreeDeleteResultState = "unknown"
	WorktreeDeleteResultStatePresent        WorktreeDeleteResultState = "present"
	WorktreeDeleteResultStateRemoving       WorktreeDeleteResultState = "removing"
	WorktreeDeleteResultStateRemoved        WorktreeDeleteResultState = "removed"
	WorktreeDeleteResultStatePreviewRevoked WorktreeDeleteResultState = "preview_revoked"
)

// WorktreeDeleteResultStates lists every known WorktreeDeleteResultState, in order.
var WorktreeDeleteResultStates = []WorktreeDeleteResultState{
	WorktreeDeleteResultStateUnknown,
	WorktreeDeleteResultStatePresent,
	WorktreeDeleteResultStateRemoving,
	WorktreeDeleteResultStateRemoved,
	WorktreeDeleteResultStatePreviewRevoked,
}

// Valid reports whether state is one of WorktreeDeleteResultStates.
func (state WorktreeDeleteResultState) Valid() bool {
	switch state {
	case WorktreeDeleteResultStateUnknown, WorktreeDeleteResultStatePresent, WorktreeDeleteResultStateRemoving,
		WorktreeDeleteResultStateRemoved, WorktreeDeleteResultStatePreviewRevoked:
		return true
	default:
		return false
	}
}

// PanesResponse is a machine's terminal host layout for the terminal browser (docs/integrations/terminal.md "Standalone terminal"): every
// workspace, tab and pane of each host, agent or plain shell. It is read from the snapshot the node already takes;
// ids are host-local (classic herdr's also per herdr session: a named session's are "@<session>:<id>", herdr.QualifyID).
type PanesResponse struct {
	Hosts []PaneHost `json:"hosts"`
}

// PaneHost is one terminal host (herdr, herdr-core, Orca…) and what it can do with a pane.
type PaneHost struct {
	Kind PaneHostKind `json:"kind"`
	// Stream: the host streams a pane's terminal (observe); without it a pane can only be read once a second.
	Stream bool `json:"stream"`
	// Control: a phone can drive a pane at its own size ("Take over").
	Control bool `json:"control"`
	// NewTab: the host can open a new shell tab in a workspace (panes.new).
	NewTab bool `json:"new_tab"`
	// Worktree: the host can make a Git worktree of a workspace's repository and open it as a workspace (worktree.create).
	Worktree bool `json:"worktree"`
	// Abilities: what else the node does with the host's workspaces, tabs and panes, for the clients' menus (#17053).
	// Clients offer an action where it says so, never by the host's name. An older node leaves it out; clients then keep
	// a table of what such a node does.
	Abilities  *PaneAbilities `json:"abilities,omitempty"`
	Workspaces []PaneSpace    `json:"workspaces"`
	Tabs       []PaneTab      `json:"tabs"`
	Panes      []PaneItem     `json:"panes"`
}

// PaneAbilities is what the node's menu methods (docs/integrations/terminal.md "Node menus") do on one terminal host,
// read from what the host implements, so a client follows a host that gains an ability without knowing its name.
type PaneAbilities struct {
	// Rename: its workspaces and tabs can be renamed (spaces rename, tabs.rename; host.Organizer).
	Rename bool `json:"rename"`
	// ClosePane: one pane can be closed (panes.close; host.Organizer).
	ClosePane bool `json:"close_pane"`
	// Split: a pane can be split in two (panes.split; host.Splitter).
	Split bool `json:"split"`
	// CloseTab: a whole tab can be closed with every pane in it (tabs.close; host.SlotCloser).
	CloseTab bool `json:"close_tab"`
	// Git: Pull, Push and Fetch run in its panes' and workspaces' folders (panes.git); false for a host whose terminals
	// the node does not drive (botmux).
	Git bool `json:"git"`
	// RunHere: "Run agent here" starts an agent in one of its plain shell panes (panes.agent): the host is the
	// default engine's and can name a pane's foreground programs.
	RunHere bool `json:"run_here"`
	// HomeSpace: this host keeps the computer's home space, the workspace of the user's own shells (panes.home, POST
	// /machines/{mid}/panes with home): the classic herdr host of a node with the pane_home_space capability. Left out
	// everywhere else, and by an older node; clients offer the home terminal on a computer only where it says so.
	HomeSpace bool `json:"home_space,omitempty"`
}

type PaneSpace struct {
	ID     PaneWorkspaceID `json:"id"`
	Label  string          `json:"label"`
	Number int             `json:"number,omitempty"`
	Cwd    string          `json:"cwd,omitempty"`
	Branch string          `json:"branch,omitempty"`
	// Role is PaneSpaceRoleHome on the computer's home space, left out on every other workspace.
	Role PaneSpaceRole `json:"role,omitempty"`
}

type PaneTab struct {
	ID          PaneTabID       `json:"id"`
	WorkspaceID PaneWorkspaceID `json:"workspace_id"`
	Label       string          `json:"label"`
	Number      int             `json:"number,omitempty"`
}

// PaneItem is one pane. Terminal is what the terminal stream calls it ("pane:<pane>", docs/protocol/protocol.md "Terminal stream");
// SessionID is set when an agent session of this machine runs in it (open that one instead: it shares the stream the
// agent's own terminal panel uses).
type PaneItem struct {
	Pane        string          `json:"pane"`
	Terminal    string          `json:"terminal"`
	TabID       PaneTabID       `json:"tab_id"`
	WorkspaceID PaneWorkspaceID `json:"workspace_id"`
	// Agent is the kind of agent running there ("claude", "codex"…), "" for a plain shell.
	Agent     string            `json:"agent,omitempty"`
	Status    PaneItemStatus    `json:"status,omitempty"` // the host's status for the agent (Status*)
	Title     string            `json:"title,omitempty"`
	Cwd       string            `json:"cwd,omitempty"`
	SessionID wireids.SessionID `json:"session_id,omitempty"`
	// Foreground is the program in front of a pane with no agent ("zsh" at its prompt, "vim", "npm"…), as the host
	// names it; nothing on the screen is read (#4754). "" when the host could not say in time.
	Foreground string `json:"foreground,omitempty"`
	// AgentSession is the stopped agent whose terminal this is: a pane Persona opened for that session, with no agent
	// in it now (#4754). "Close finished terminals" closes these (panes.close_finished).
	AgentSession string `json:"agent_session,omitempty"`
}

// NewShellResult is what panes.new opened.
type NewShellResult struct {
	Pane     string    `json:"pane"`
	Terminal string    `json:"terminal"`
	TabID    PaneTabID `json:"tab_id,omitempty"`
}

// PaneSplitResult is what panes.split opened: the new pane next to the one split.
type PaneSplitResult struct {
	Pane     string `json:"pane"`
	Terminal string `json:"terminal"`
}

// PaneGitResult is what panes.git did in a pane's or workspace's directory. Outcome is what came of it, for clients to
// say in their own language (GitOutcome…); Message the same in English for older clients; Output what git printed
// (cut short).
type PaneGitResult struct {
	Op      string `json:"op"`
	Outcome string `json:"outcome,omitempty"`
	Message string `json:"message"`
	Output  string `json:"output,omitempty"`
}

// The outcomes of panes.git (#1888).
const (
	GitOutcomeFetched       = "fetched"
	GitOutcomeUpToDate      = "up_to_date"
	GitOutcomePulled        = "pulled"
	GitOutcomeNothingToPush = "nothing_to_push"
	GitOutcomePushed        = "pushed"
)

// WorktreePrepare is what worktree.prepare knows of a workspace's repository, for the "New worktree…" dialog. Path is the
// directory the host puts a repository's checkouts under (`<dir>/<repo>`): a checkout of branch b goes in
// Path + "/" + Slug(b), the host's own naming, which is what the dialog fills in from the branch.
type WorktreePrepare struct {
	Root     string `json:"root"`
	RepoName string `json:"repoName"`
	// Branch is the branch checked out in the workspace ("" on a detached HEAD).
	Branch string `json:"branch"`
	Path   string `json:"path"`
	// ChooseParent permits parent_workspace_id independently of the source workspace. Old nodes omit it.
	ChooseParent bool `json:"choose_parent,omitempty"`
	// AutomaticName permits an unnamed create. The host owns naming when supported, otherwise the node chooses a unique name.
	AutomaticName bool `json:"automatic_name,omitempty"`
	// Composer exposes the owning runtime's creation choices; absent on older nodes.
	Composer *WorktreeComposer `json:"composer,omitempty"`
	// Existing is a successfully inspected clean, idle checkout of the requested branch.
	// Absent when the branch is not checked out, no branch was requested, or the node predates branch lookup.
	Existing *WorktreeCheckout `json:"existing,omitempty"`
}

type WorktreeCheckout struct {
	Path   string `json:"path"`
	Branch string `json:"branch"`
	// InCheckouts: the checkout lies in the folder where checkouts of this repository go (WorktreePrepare.Path), not
	// the main checkout or a folder of the user's own. Older nodes leave it out.
	InCheckouts bool `json:"in_checkouts,omitempty"`
}

type WorktreeComposer struct {
	Capabilities []string         `json:"capabilities"`
	Project      string           `json:"project"`
	BaseRef      string           `json:"base_ref"`
	Refs         []string         `json:"refs"`
	Presets      []WorktreePreset `json:"presets"`
}

type WorktreePreset struct {
	ID          WorktreePresetID `json:"id"`
	Name        string           `json:"name,omitempty"`
	Directories []string         `json:"directories"`
}

// WorktreeAdded is the worktree worktree.add made for a new agent (#6115): its checkout, its branch, the repository's root.
// WorkspaceID is the workspace a runtime engine made it as (Paseo's, docs/integrations/runtimes.md "Workspaces"), when one did.
type WorktreeAdded struct {
	Path        string          `json:"path"`
	Branch      string          `json:"branch"`
	Root        string          `json:"root"`
	WorkspaceID PaneWorkspaceID `json:"workspace_id,omitempty"`
}

// WorktreeSnapshot is what worktree.snapshot made (#2173): a detached checkout of Root's HEAD at Path with Root's
// uncommitted change in it, for a reviewer to read without touching Root. Skipped counts the untracked files left
// out (over the copy's limits).
type WorktreeSnapshot struct {
	Path    string `json:"path"`
	Root    string `json:"root"`
	Head    string `json:"head"`
	Skipped int    `json:"skipped,omitempty"`
}

// WorktreeStatus is what worktree.status says of a directory (#6115): whether it is a linked Git worktree, whether
// Persona made it (it lies under the directory the computer puts this repository's checkouts in), and what removing
// it would lose: changed files, and commits not on the branch the repository's main checkout is on. Checkouts is the
// directory a new agent's worktree of this repository goes under, for any folder in a repository.
type WorktreeStatus struct {
	Worktree   bool   `json:"worktree"`
	Ours       bool   `json:"ours"`
	Path       string `json:"path,omitempty"`
	Branch     string `json:"branch,omitempty"`
	Root       string `json:"root,omitempty"`
	MainBranch string `json:"main_branch,omitempty"`
	Checkouts  string `json:"checkouts,omitempty"`
	Dirty      int    `json:"dirty"`
	Unmerged   int    `json:"unmerged"`
	// Port and PortRange: the block of ports the node gives this linked worktree's start tabs for dev servers
	// (PERSONA_PORT, PERSONA_PORT_RANGE, PORT; #23209). Absent for the main checkout and on runtime engines.
	Port      int    `json:"port,omitempty"`
	PortRange string `json:"port_range,omitempty"`
}

// WorktreeRemoved is what worktree.remove did.
type WorktreeRemoved struct {
	Removed       bool `json:"removed"`
	BranchDeleted bool `json:"branch_deleted"`
}

// WorktreeReclaimed is worktree.reclaim's answer (#23208): a closed task's own worktree was removed (its branch kept)
// because nothing in it would be lost. Every other outcome is a coded refusal.
type WorktreeReclaimed struct {
	Removed bool   `json:"removed"`
	Path    string `json:"path"`
	Branch  string `json:"branch"`
}

// WorktreeCreateResult is what worktree.create opened: the new workspace, and the checkout it is in.
type WorktreeCreateResult struct {
	WorkspaceID       PaneWorkspaceID `json:"workspace_id"`
	ParentWorkspaceID PaneWorkspaceID `json:"parent_workspace_id,omitempty"`
	TabID             PaneTabID       `json:"tab_id,omitempty"`
	Pane              string          `json:"pane,omitempty"`
	Terminal          string          `json:"terminal,omitempty"`
	Path              string          `json:"path"`
	Branch            string          `json:"branch"`
}

// WorktreeDeletePreview binds confirmation to a host-owned workspace and an opaque, short-lived node token.
type WorktreeDeletePreview struct {
	WorkspaceID  PaneWorkspaceID           `json:"workspace_id"`
	Kind         WorktreeDeletePreviewKind `json:"kind"`
	HostID       PaneHostID                `json:"host_id"`
	InstanceID   WorktreeInstanceID        `json:"instance_id"`
	Path         string                    `json:"path"`
	Branch       string                    `json:"branch"`
	Dirty        int                       `json:"dirty"`
	Folder       bool                      `json:"folder"`
	PreviewToken string                    `json:"preview_token"`
	CloseOnly    bool                      `json:"close_only,omitempty"`
}

// WorktreeDeleteResult reports completion separately from runtime acceptance or an ambiguous transport outcome.
type WorktreeDeleteResult struct {
	WorkspaceID   PaneWorkspaceID           `json:"workspace_id"`
	Removed       bool                      `json:"removed"`
	State         WorktreeDeleteResultState `json:"state"`
	BranchDeleted bool                      `json:"branch_deleted,omitempty"`
	// Present only when this Herdr node can atomically surrender the exact device's unspent token.
	CanRevokePreview    bool   `json:"can_revoke_preview,omitempty"`
	RevokedPreviewToken string `json:"revoked_preview_token,omitempty"`
}
