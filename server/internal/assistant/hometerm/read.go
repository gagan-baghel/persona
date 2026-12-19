package hometerm

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

const (
	defaultLines = 60
	mostLines    = 200
	// readAbove is how many lines a read asks the node for above the ones it keeps, so masking (clean.go) sees a
	// secret that starts above them: a private key's BEGIN line.
	readAbove = 200
	// mostBytes is about how much text one answer keeps: the newest whole lines that fit.
	mostBytes = 8 << 10
)

// reader answers home_terminal_read over its host. It keeps nothing between calls.
type reader struct{ host Host }

type readArgs struct {
	Machine string `json:"machine"`
	Tab     string `json:"tab"`
	Lines   int    `json:"lines"`
}

// paneList is the part of a node's panes.list answer (proto.PanesResponse) this tool reads, decoded on its own so an
// older or newer node's other fields mean nothing here.
type paneList struct {
	Hosts []paneHost `json:"hosts"`
}

type paneHost struct {
	Workspaces []paneSpace `json:"workspaces"`
	Tabs       []paneTab   `json:"tabs"`
	Panes      []paneItem  `json:"panes"`
}

type paneSpace struct {
	ID    string              `json:"id"`
	Label string              `json:"label"`
	Role  proto.PaneSpaceRole `json:"role"` // proto.PaneSpaceRoleHome on the space a node marks as the home space
}

type paneTab struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspace_id"`
	Label       string `json:"label"`
	Number      int    `json:"number"`
}

type paneItem struct {
	Pane         string `json:"pane"`
	TabID        string `json:"tab_id"`
	WorkspaceID  string `json:"workspace_id"`
	Agent        string `json:"agent"`
	SessionID    string `json:"session_id"`
	AgentSession string `json:"agent_session"`
	Title        string `json:"title"`
	Foreground   string `json:"foreground"`
}

// plainShell says whether p is a plain shell: no Agent runs there, no session of this computer is in it, and it is no
// stopped Agent's terminal (which still holds that Agent's conversation).
func (p paneItem) plainShell() bool {
	return p.Agent == "" && p.SessionID == "" && p.AgentSession == ""
}

// shell is one plain shell of the home space, with its tab.
type shell struct {
	pane paneItem
	tab  paneTab
	// split: its tab holds more than one plain shell, so the tab alone does not say which.
	split bool
}

// pick is what a listing tells the model to pass as tab for s: the tab's id, or the pane's in a split tab or when the
// host gave the pane no tab id (an empty tab is no answer: a call with it lists again), so matching finds s by it.
func (s shell) pick() string {
	if s.split {
		return s.pane.Pane
	}
	return cmp.Or(s.tab.ID, s.pane.Pane)
}

// read answers a call the gate let through: the computer's home space's plain shells, the one the call names (or the
// only one) read, or the ones to choose from.
func (r reader) read(ctx context.Context, raw json.RawMessage) (string, error) {
	var a readArgs
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return "", fmt.Errorf("%s: arguments: %v", ToolName, err)
	}
	d, err := r.computer(ctx, a.Machine)
	if err != nil {
		return "", err
	}
	name := cmp.Or(d.Name, d.ID)
	if !d.Reachable {
		return "", fmt.Errorf("%s is offline: its terminals cannot be read now", name)
	}
	var list paneList
	if err := r.host.Call(ctx, d.ID, "panes.list", map[string]any{}, &list); err != nil {
		return "", fmt.Errorf("could not list the terminals on %s: %v", name, err)
	}
	shells, ok := homeShells(list)
	if !ok {
		return "", fmt.Errorf("no My terminals space on %s yet (the owner opens one from Terminal in Persona), or "+
			"Persona on that computer needs an update", name)
	}
	if len(shells) == 0 {
		return "", fmt.Errorf("no shell is open in My terminals on %s", name)
	}
	asked := strings.TrimSpace(a.Tab)
	chosen := shells
	if asked != "" {
		chosen = matching(shells, asked)
	}
	switch len(chosen) {
	case 1:
		return r.screen(ctx, d.ID, name, chosen[0], lines(a.Lines))
	case 0: // none matches: every shell, to choose from
		return listing(name, asked, false, shells), nil
	default:
		return listing(name, asked, true, chosen), nil
	}
}

// computer is the computer named by id or, when no id is it, by its one name (any case).
func (r reader) computer(ctx context.Context, machine string) (assistantwire.Device, error) {
	machine = strings.TrimSpace(machine)
	if machine == "" {
		return assistantwire.Device{}, errors.New("machine: name the computer, by id or name (machines_list has them)")
	}
	var named []assistantwire.Device
	for _, d := range r.host.DeviceList(ctx) {
		if d.ID == machine {
			return d, nil
		}
		if strings.EqualFold(d.Name, machine) {
			named = append(named, d)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return assistantwire.Device{}, fmt.Errorf("no computer %q (machines_list has them)", machine)
	default:
		return assistantwire.Device{}, fmt.Errorf("several computers are named %q: pass its id (machines_list has them)",
			machine)
	}
}

// homeShells are the plain shells of the space the node marks as the computer's home space, in tab order; false when
// no host marks one (an older node never does). The space is the node's to say: a space only labelled like it is not
// it. Ids are a host's own, so the shells are looked up in the host that marks the space.
func homeShells(list paneList) ([]shell, bool) {
	for _, h := range list.Hosts {
		i := slices.IndexFunc(h.Workspaces, func(w paneSpace) bool { return w.Role == proto.PaneSpaceRoleHome })
		if i < 0 {
			continue
		}
		space := h.Workspaces[i].ID
		var out []shell
		perTab := map[string]int{}
		for _, p := range h.Panes {
			if p.WorkspaceID != space || !p.plainShell() || p.Pane == "" {
				continue
			}
			t := paneTab{ID: p.TabID}
			if j := slices.IndexFunc(h.Tabs, func(t paneTab) bool { return t.ID == p.TabID }); j >= 0 {
				t = h.Tabs[j]
			}
			if t.WorkspaceID != "" && t.WorkspaceID != space { // a pane whose tab the host lists in another space
				continue
			}
			out = append(out, shell{pane: p, tab: t})
			perTab[p.TabID]++
		}
		for k := range out {
			out[k].split = perTab[out[k].pane.TabID] > 1
		}
		slices.SortStableFunc(out, func(a, b shell) int { return cmp.Compare(a.tab.Number, b.tab.Number) })
		return out, true
	}
	return nil, false
}

// matching are the shells asked names: the pane by its id (or its terminal address "pane:<id>"), else a tab by its
// id, else tabs by their label (any case), else a tab by its number.
func matching(shells []shell, asked string) []shell {
	pane := strings.TrimPrefix(asked, "pane:")
	for _, s := range shells {
		if s.pane.Pane == pane {
			return []shell{s}
		}
	}
	for _, same := range []func(shell) bool{
		func(s shell) bool { return s.tab.ID == asked },
		func(s shell) bool { return strings.EqualFold(strings.TrimSpace(s.tab.Label), asked) },
		func(s shell) bool {
			n, err := strconv.Atoi(asked)
			return err == nil && s.tab.Number > 0 && s.tab.Number == n
		},
	} {
		var out []shell
		for _, s := range shells {
			if same(s) {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// listing is the answer that reads nothing: the shells to choose from. asked is the tab the call named, if any, and
// matched says whether these shells are the ones it matches (several) or, none matching, every open one.
func listing(computer, asked string, matched bool, shells []shell) string {
	rows := make([]prompts.HomeTerminalShell, 0, len(shells))
	for _, s := range shells {
		rows = append(rows, prompts.HomeTerminalShell{Tab: s.pick(), Number: s.tab.Number, Label: s.tab.Label,
			Title: s.pane.Title, Program: s.pane.Foreground})
	}
	return prompts.RenderHomeTerminalRead(prompts.HomeTerminalRead{Computer: computer, Asked: asked, Matched: matched,
		Shells: rows})
}

// lines is how many lines a call reads: 60 unless it says, at most 200.
func lines(asked int) int {
	if asked <= 0 {
		return defaultLines
	}
	return min(asked, mostLines)
}

// screen reads the newest n lines of shell s on machine (named computer) and answers with their cleaned text
// (clean.go).
func (r reader) screen(ctx context.Context, machine, computer string, s shell, n int) (string, error) {
	var scr struct {
		Text   string `json:"text"`
		Status string `json:"status"`
	}
	params := map[string]any{"session_id": "pane:" + s.pane.Pane, "source": "recent", "lines": n + readAbove}
	if err := r.host.Call(ctx, machine, "session.screen", params, &scr); err != nil {
		return "", fmt.Errorf("could not read the shell on %s: %v", computer, err)
	}
	if scr.Text == "" && scr.Status == proto.StatusOffline { // the node no longer lists the pane
		return "", fmt.Errorf("that shell on %s is not open any more: call again without tab to see the open ones", computer)
	}
	text, kept, cut := tail(newest(transcript.MaskSecrets(headlessKey(plain(scr.Text))), n), mostBytes)
	return prompts.RenderHomeTerminalRead(prompts.HomeTerminalRead{Computer: computer, Tab: cmp.Or(s.tab.Label, s.pick()),
		Program: s.pane.Foreground, Lines: kept, Cut: cut, Text: text}), nil
}
