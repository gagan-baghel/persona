// Package filetransfer is the file_transfer tool: it resolves the other computer an Agent names among the owner's
// physical computers, checks the request, and copies files or folders between the two nodes through the
// manager's devices. It moved out of the assistant root package (#24283); the root resolves the caller and hands
// in the devices.
//
//persona:layer library
package filetransfer

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/proto"
)

// Wait bounds one transfer call: the largest transfer over a slow link, including folder pack/unpack.
const Wait = 90 * time.Minute

// Physical exposes the manager's physical device table and node-to-node transfer RPC.
type Physical interface {
	Has(id string) bool
	Canonical(id string) string
	Summary(id string) (devices.Summary, bool)
	List() []devices.Summary
	AgentTransfer(ctx context.Context, t devices.AgentTransfer) (devices.AgentTransferResult, error)
}

// call carries the resolved caller context and collaborators for one file_transfer invocation.
type call struct {
	Enabled     bool
	Physical    Physical
	Catalog     []devices.Summary
	Here        string
	Session     string
	Assistant   bool
	Args        json.RawMessage
	SameMachine func(a, b string) bool
	TrustErr    func(ctx context.Context, id string) error
}

// PathValid reports whether p is an absolute or home-relative (~/...) path.
func PathValid(p string) bool {
	return p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, "/") || filepath.VolumeName(p) != "" || IsWindowsAbs(p)
}

// IsWindowsAbs reports whether p starts with a Windows drive prefix (C:\... or C:/...).
func IsWindowsAbs(p string) bool {
	return len(p) >= 3 && (p[0] >= 'A' && p[0] <= 'Z' || p[0] >= 'a' && p[0] <= 'z') && p[1] == ':' && (p[2] == '\\' || p[2] == '/')
}

// MachineName returns the physical computer's display name, falling back to its id.
func MachineName(phys Physical, id string) string {
	if phys != nil && id != "" {
		if d, ok := phys.Summary(id); ok && d.Name != "" {
			return d.Name
		}
	}
	return id
}

func matchMachine(list []devices.Summary, query string) (devices.Summary, bool) {
	for _, m := range list {
		if m.ID == query {
			return m, true
		}
	}
	for _, m := range list {
		if strings.EqualFold(m.Name, query) || strings.EqualFold(m.SSHHost, query) {
			return m, true
		}
	}
	return devices.Summary{}, false
}

// Target resolves query (an id, display name, or ssh alias) to a physical computer known to phys,
// ignoring projected logical roots that share a display name or outlive a removed physical machine.
func Target(phys Physical, catalog []devices.Summary, query string) (id, name string, ok bool) {
	physical := make([]devices.Summary, 0, len(catalog))
	for _, m := range catalog {
		if phys.Has(m.ID) {
			physical = append(physical, m)
		}
	}
	if other, found := matchMachine(physical, query); found {
		otherID := phys.Canonical(other.ID)
		return otherID, cmp.Or(other.Name, MachineName(phys, otherID)), true
	}
	if phys.Has(query) {
		otherID := phys.Canonical(query)
		return otherID, MachineName(phys, otherID), true
	}
	for _, d := range phys.List() {
		if d.ID == query || strings.EqualFold(d.Name, query) {
			otherID := phys.Canonical(d.ID)
			return otherID, cmp.Or(d.Name, otherID), true
		}
	}
	return "", "", false
}

// computer is one reachable target computer as direction "list" presents it.
type computer struct {
	ID, Name, Home, State string
}

// Computers lists confirmed physical computers other than here.
func Computers(ctx context.Context, phys Physical, here string, sameMachine func(a, b string) bool, trustErr func(context.Context, string) error) []computer {
	var out []computer
	for _, d := range phys.List() {
		id := phys.Canonical(d.ID)
		if id == here || (sameMachine != nil && sameMachine(id, here)) || (trustErr != nil && trustErr(ctx, id) != nil) {
			continue
		}
		state := "offline"
		if d.Online {
			state = "online"
		}
		out = append(out, computer{ID: id, Name: cmp.Or(d.Name, id), Home: d.Home, State: state})
	}
	slices.SortFunc(out, func(a, b computer) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// FormatList formats direction "list".
func FormatList(ctx context.Context, phys Physical, here string, sameMachine func(a, b string) bool, trustErr func(context.Context, string) error) string {
	list := Computers(ctx, phys, here, sameMachine, trustErr)
	if len(list) == 0 {
		return "There is no other computer of the user's to copy files to or from (computers not yet confirmed are left out)."
	}
	var b strings.Builder
	fmt.Fprintf(&b, "You are on %s. The other computers (id, name, state, home):", MachineName(phys, here))
	for _, c := range list {
		fmt.Fprintf(&b, "\n- %s, %s, %s, %s", c.ID, c.Name, c.State, cmp.Or(c.Home, "home unknown"))
	}
	b.WriteString("\nOnly an online computer can send or receive.")
	return b.String()
}

// FormatNames lists the computers for an error: "computers: a (online), b (offline)".
func FormatNames(ctx context.Context, phys Physical, here string, sameMachine func(a, b string) bool, trustErr func(context.Context, string) error) string {
	list := Computers(ctx, phys, here, sameMachine, trustErr)
	if len(list) == 0 {
		return "there is no other computer to use"
	}
	names := make([]string, 0, len(list))
	for _, c := range list {
		names = append(names, fmt.Sprintf("%s (%s)", c.ID, c.State))
	}
	return "computers: " + strings.Join(names, ", ")
}

// Execute validates and runs a single file_transfer call against the physical devices: enabled is the manager's
// switch, catalog the computers the caller may name, here the caller's machine, args the tool's arguments.
func Execute(ctx context.Context, enabled bool, phys Physical, catalog []devices.Summary, here, session string, assistant bool,
	args json.RawMessage, sameMachine func(a, b string) bool, trustErr func(ctx context.Context, id string) error) (string, error) {
	return execute(ctx, call{Enabled: enabled, Physical: phys, Catalog: catalog, Here: here, Session: session, Assistant: assistant,
		Args: args, SameMachine: sameMachine, TrustErr: trustErr})
}

func execute(ctx context.Context, c call) (string, error) {
	if !c.Enabled {
		return "", errors.New("moving files between computers is switched off (agents.file_transfer.enabled in manager.json); nothing was copied")
	}
	if c.Physical == nil {
		return "", errors.New("this Persona cannot reach the computers' connections, so files cannot be moved between them; nothing was copied")
	}
	var a struct {
		Direction string `json:"direction"`
		Machine   string `json:"machine"`
		Path      string `json:"path"`
		Dest      string `json:"dest"`
		Overwrite bool   `json:"overwrite"`
	}
	if len(c.Args) > 0 {
		if err := json.Unmarshal(c.Args, &a); err != nil {
			return "", fmt.Errorf("arguments: %v", err)
		}
	}
	a.Direction, a.Machine, a.Path, a.Dest = strings.TrimSpace(a.Direction), strings.TrimSpace(a.Machine), strings.TrimSpace(a.Path), strings.TrimSpace(a.Dest)
	here := c.Physical.Canonical(c.Here)
	switch a.Direction {
	case "list":
		return FormatList(ctx, c.Physical, here, c.SameMachine, c.TrustErr), nil
	case "send", "fetch":
	default:
		return "", errors.New(`direction must be "send", "fetch" or "list"; nothing was copied`)
	}
	switch {
	case a.Machine == "":
		return "", fmt.Errorf("machine is required (the other computer; %s); nothing was copied", FormatNames(ctx, c.Physical, here, c.SameMachine, c.TrustErr))
	case a.Path == "":
		return "", errors.New("path is required: the file or folder to copy; nothing was copied")
	case !PathValid(a.Path):
		return "", fmt.Errorf("path %q must be absolute or start with ~/ (the home of the computer it is on); nothing was copied", a.Path)
	case a.Dest != "" && !PathValid(a.Dest):
		return "", fmt.Errorf("dest %q must be absolute or start with ~/ (the home of the receiving computer); nothing was copied", a.Dest)
	}
	otherID, name, ok := Target(c.Physical, c.Catalog, a.Machine)
	if !ok {
		return "", fmt.Errorf("there is no computer %q (%s); nothing was copied", a.Machine, FormatNames(ctx, c.Physical, here, c.SameMachine, c.TrustErr))
	}
	switch {
	case otherID == here || (c.SameMachine != nil && c.SameMachine(otherID, here)):
		return "", errors.New("that is the computer you run on: copy files there with your own tools (cp, mv); nothing was copied")
	case c.TrustErr != nil && c.TrustErr(ctx, otherID) != nil:
		return "", fmt.Errorf("%s is not confirmed in Persona yet: files are not moved to or from it until the user confirms it; nothing was copied", name)
	}
	t := devices.AgentTransfer{
		From: here, To: otherID, Path: a.Path, Dest: a.Dest, Overwrite: a.Overwrite,
		CallerMachine: here, CallerSession: c.Session, Assistant: c.Assistant, Direction: a.Direction,
	}
	if a.Direction == "fetch" {
		t.From, t.To = otherID, here
	}
	cctx, cancel := context.WithTimeout(ctx, Wait)
	defer cancel()
	res, err := c.Physical.AgentTransfer(cctx, t)
	if err != nil {
		return "", fmt.Errorf("%w; nothing was copied", err)
	}
	return FormatDone(c.Physical, t, res), nil
}

// FormatDone formats a completed transfer result for the model.
func FormatDone(phys Physical, t devices.AgentTransfer, res devices.AgentTransferResult) string {
	from, to := MachineName(phys, t.From), MachineName(phys, t.To)
	var b strings.Builder
	if res.Kind == proto.FilePackDir {
		fmt.Fprintf(&b, "Copied the folder %s (%d files, %s) from %s:%s to %s:%s.", res.Name, res.Files, ByteSize(res.Bytes),
			from, res.Source, to, res.ResultPath)
		if res.Skipped > 0 {
			fmt.Fprintf(&b, " Left out %d entries (credentials by their name, links, special or unreadable files)", res.Skipped)
			if len(res.SkippedNames) > 0 {
				fmt.Fprintf(&b, ", among them: %s", strings.Join(res.SkippedNames, ", "))
			}
			b.WriteString(".")
		}
		fmt.Fprintf(&b, " It went as a %s zip with SHA-256 %s, checked on %s before it was unpacked.", ByteSize(res.Size), res.SHA256, to)
	} else {
		fmt.Fprintf(&b, "Copied %s (%s) from %s:%s to %s:%s. SHA-256 %s, checked on %s before the file got its name.",
			res.Name, ByteSize(res.Size), from, res.Source, to, res.ResultPath, res.SHA256, to)
	}
	return b.String()
}

// ByteSize formats n bytes as 512 B, 3.4 KB, 12.0 MB, 1.5 GB.
func ByteSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	case n < 1<<30:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}
