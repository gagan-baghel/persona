package scriptcli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/wireids"
)

const directionCallTimeout = 30 * time.Second

const (
	createDirectionUsage = "scriptcli-direction.create_usage"
	writeProgressUsage   = "scriptcli-direction.write_usage"
	fileSessionUsage     = "scriptcli-direction.file_usage"
)

// CreateDirection runs `personad create-direction` and returns its exit code.
func CreateDirection(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return Default().CreateDirection(ctx, args, stdout, stderr)
}

// WriteProgress runs `personad write-progress` and returns its exit code.
func WriteProgress(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return Default().WriteProgress(ctx, args, stdout, stderr)
}

// FileSession runs `personad file-session` and returns its exit code.
func FileSession(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return Default().FileSession(ctx, args, stdout, stderr)
}

// CreateDirection creates a direction through one local node.sock request. An explicitly supplied machine and session
// are a pair; nothing is inferred from the caller's environment or working directory.
func (r Runner) CreateDirection(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	lang := i18n.Terminal()
	fs := newFlags("create-direction")
	project := fs.String("project", "", "")
	machine := fs.String("machine", "", "")
	session := fs.String("session", "", "")
	pos, err := split(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, i18n.T(lang, createDirectionUsage))
		return ExitOK
	}
	if err != nil {
		return directionUsageError(stderr, lang, "create-direction", createDirectionUsage, "invalid_flags", i18n.Args{"reason": err.Error()})
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return directionUsageError(stderr, lang, "create-direction", createDirectionUsage, "name_required", nil)
	}
	if strings.TrimSpace(*project) == "" {
		return directionUsageError(stderr, lang, "create-direction", createDirectionUsage, "project_required", nil)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["machine"] != set["session"] || set["machine"] && (strings.TrimSpace(*machine) == "" || strings.TrimSpace(*session) == "") {
		return directionUsageError(stderr, lang, "create-direction", createDirectionUsage, "agent_pair", nil)
	}
	req := nodeclient.DirectionCreateRequest{Name: pos[0], Project: *project, MachineID: *machine, SessionID: *session}
	return r.directionCall(ctx, "create-direction", stdout, stderr, func(ctx context.Context) (nodeclient.DirectionReply, error) {
		return nodeclient.CreateDirectionNode(ctx, r.Dial, req)
	})
}

// WriteProgress replaces a direction's progress text through one local node.sock request. Links alone are not a
// progress report; at least one text field must be non-empty. Omitted text fields are sent as empty strings.
func (r Runner) WriteProgress(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	lang := i18n.Terminal()
	fs := newFlags("write-progress")
	reached := fs.String("reached", "", "")
	doing := fs.String("doing", "", "")
	needsYou := fs.String("needs-you", "", "")
	var links directionLinks
	fs.Var(&links, "link", "")
	pos, err := split(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, i18n.T(lang, writeProgressUsage))
		return ExitOK
	}
	if err != nil {
		return directionUsageError(stderr, lang, "write-progress", writeProgressUsage, "invalid_flags", i18n.Args{"reason": err.Error()})
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return directionUsageError(stderr, lang, "write-progress", writeProgressUsage, "id_required", nil)
	}
	if strings.TrimSpace(*reached) == "" && strings.TrimSpace(*doing) == "" && strings.TrimSpace(*needsYou) == "" {
		return directionUsageError(stderr, lang, "write-progress", writeProgressUsage, "progress_required", nil)
	}
	req := nodeclient.DirectionProgressRequest{ID: pos[0], Reached: *reached, Doing: *doing, NeedsYou: *needsYou, Links: links}
	return r.directionCall(ctx, "write-progress", stdout, stderr, func(ctx context.Context) (nodeclient.DirectionReply, error) {
		return nodeclient.WriteDirectionProgressNode(ctx, r.Dial, req)
	})
}

// FileSession silently files, moves, sets on its own, or removes a session's direction filing through one local
// node.sock request, or with --get reads it (#33333). Omitting --machine lets the local node fill in its canonical
// machine_id.
func (r Runner) FileSession(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	lang := i18n.Terminal()
	fs := newFlags("file-session")
	machine := fs.String("machine", "", "")
	session := fs.String("session", "", "")
	direction := fs.String("direction", "", "")
	own := fs.Bool("own", false, "")
	remove := fs.Bool("remove", false, "")
	get := fs.Bool("get", false, "")
	pos, err := split(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, i18n.T(lang, fileSessionUsage))
		return ExitOK
	}
	if err != nil {
		return directionUsageError(stderr, lang, "file-session", fileSessionUsage, "invalid_flags", i18n.Args{"reason": err.Error()})
	}
	if len(pos) > 0 {
		return directionUsageError(stderr, lang, "file-session", fileSessionUsage, "file_no_positional", nil)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["machine"] && strings.TrimSpace(*machine) == "" {
		return directionUsageError(stderr, lang, "file-session", fileSessionUsage, "machine_non_empty", nil)
	}
	if strings.TrimSpace(*session) == "" {
		return directionUsageError(stderr, lang, "file-session", fileSessionUsage, "session_required", nil)
	}
	hasDir := set["direction"]
	modes := 0
	if hasDir {
		modes++
	}
	if *own {
		modes++
	}
	if *remove {
		modes++
	}
	if *get {
		modes++
	}
	if modes != 1 {
		return directionUsageError(stderr, lang, "file-session", fileSessionUsage, "file_target_mode", nil)
	}
	if hasDir && strings.TrimSpace(*direction) == "" {
		return directionUsageError(stderr, lang, "file-session", fileSessionUsage, "direction_non_empty", nil)
	}
	if *get {
		return r.readFiling(ctx, assistantwire.DirectionFilingRequest{
			MachineID: wireids.MachineID(strings.TrimSpace(*machine)),
			SessionID: wireids.SessionID(strings.TrimSpace(*session)),
		}, stdout, stderr)
	}
	req := assistantwire.DirectionFileRequest{
		MachineID: wireids.MachineID(strings.TrimSpace(*machine)),
		SessionID: wireids.SessionID(strings.TrimSpace(*session)),
	}
	switch {
	case hasDir:
		d := strings.TrimSpace(*direction)
		req.Direction = &d
	case *own:
		empty := ""
		req.Direction = &empty
	case *remove:
		req.Direction = nil
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, directionCallTimeout)
	defer cancel()
	rep, err := nodeclient.FileDirectionSessionNode(ctx, r.Dial, req)
	if parent.Err() != nil {
		return ExitInterrupted
	}
	if err != nil {
		why := err.Error()
		if errors.Is(err, nodeclient.ErrNoNode) {
			why = i18n.T(i18n.Terminal(), "scriptcli-notify.no_node")
		}
		fmt.Fprintf(stderr, "personad file-session: %s\n", why)
		return ExitUnreachable
	}
	switch rep.Status {
	case assistantwire.DirectionFileOK:
		out, err := json.Marshal(struct {
			Status    assistantwire.DirectionFileStatus `json:"status"`
			Direction *string                           `json:"direction"`
			Previous  *string                           `json:"previous"`
			Changed   bool                              `json:"changed"`
		}{
			Status:    rep.Status,
			Direction: rep.Direction,
			Previous:  rep.Previous,
			Changed:   rep.Changed,
		})
		if err != nil {
			fmt.Fprintf(stderr, "personad file-session: %v\n", err)
			return ExitUnreachable
		}
		_, _ = stdout.Write(append(out, '\n'))
		return ExitOK
	case assistantwire.DirectionFileInvalid:
		directionFileReplyError(stderr, rep)
		return ExitUsage
	case assistantwire.DirectionFileFailed:
		directionFileReplyError(stderr, rep)
		return ExitDenied
	default:
		directionFileReplyError(stderr, rep)
		return ExitUnreachable
	}
}

// readFiling is `personad file-session --get`: one bounded read of the session's filing, printed as
// {"status":"ok","direction":<id>|""|null[,"project":<slug>]}. It writes nothing, so its exit codes only report the read.
func (r Runner) readFiling(ctx context.Context, req assistantwire.DirectionFilingRequest, stdout, stderr io.Writer) int {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, directionCallTimeout)
	defer cancel()
	rep, err := nodeclient.ReadDirectionFilingNode(ctx, r.Dial, req)
	if parent.Err() != nil {
		return ExitInterrupted
	}
	if err != nil {
		why := err.Error()
		if errors.Is(err, nodeclient.ErrNoNode) {
			why = i18n.T(i18n.Terminal(), "scriptcli-notify.no_node")
		}
		fmt.Fprintf(stderr, "personad file-session: %s\n", why)
		return ExitUnreachable
	}
	fail := assistantwire.DirectionFileReply{Status: rep.Status, Code: rep.Code, Message: rep.Message}
	switch rep.Status {
	case assistantwire.DirectionFileOK:
		out, err := json.Marshal(struct {
			Status    assistantwire.DirectionFileStatus `json:"status"`
			Direction *string                           `json:"direction"`
			Project   string                            `json:"project,omitempty"`
		}{Status: rep.Status, Direction: rep.Direction, Project: rep.Project})
		if err != nil {
			fmt.Fprintf(stderr, "personad file-session: %v\n", err)
			return ExitUnreachable
		}
		_, _ = stdout.Write(append(out, '\n'))
		return ExitOK
	case assistantwire.DirectionFileInvalid:
		directionFileReplyError(stderr, fail)
		return ExitUsage
	case assistantwire.DirectionFileFailed:
		directionFileReplyError(stderr, fail)
		return ExitDenied
	default:
		directionFileReplyError(stderr, fail)
		return ExitUnreachable
	}
}

func directionFileReplyError(stderr io.Writer, rep assistantwire.DirectionFileReply) {
	why := rep.Message
	if why == "" {
		why = rep.Code
	}
	if why == "" {
		why = string(rep.Status)
	}
	fmt.Fprintf(stderr, "personad file-session: %s\n", why)
}

// directionLinks collects repeated --link values verbatim: commas are ordinary URL characters, not separators.
type directionLinks []string

func (l *directionLinks) String() string { return strings.Join(*l, ",") }
func (l *directionLinks) Set(value string) error {
	*l = append(*l, value)
	return nil
}

func directionUsageError(stderr io.Writer, lang i18n.Lang, command, usage, message string, args i18n.Args) int {
	fmt.Fprintf(stderr, "personad %s: %s\n%s\n", command, i18n.T(lang, "scriptcli-direction."+message, args), i18n.T(lang, usage))
	return ExitUsage
}

// directionCall bounds one write and maps the shared reply to the script CLI's streams and exit codes. In particular,
// it has no reconnect loop: after an uncertain transport result the caller decides whether to write again.
func (r Runner) directionCall(ctx context.Context, command string, stdout, stderr io.Writer, call func(context.Context) (nodeclient.DirectionReply, error)) int {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, directionCallTimeout)
	defer cancel()
	rep, err := call(ctx)
	if parent.Err() != nil {
		return ExitInterrupted
	}
	if err != nil {
		why := err.Error()
		if errors.Is(err, nodeclient.ErrNoNode) {
			why = i18n.T(i18n.Terminal(), "scriptcli-notify.no_node")
		}
		fmt.Fprintf(stderr, "personad %s: %s\n", command, why)
		return ExitUnreachable
	}
	switch rep.Status {
	case nodeclient.DirectionOK:
		out, err := json.Marshal(struct {
			Leader json.RawMessage `json:"leader"`
		}{Leader: rep.Leader})
		if err != nil { // directionNode has already required an object; keep stdout machine-readable if that changes.
			fmt.Fprintf(stderr, "personad %s: %v\n", command, err)
			return ExitUnreachable
		}
		_, _ = stdout.Write(append(out, '\n'))
		return ExitOK
	case nodeclient.DirectionInvalid:
		directionReplyError(stderr, command, rep)
		return ExitUsage
	case nodeclient.DirectionFailed:
		directionReplyError(stderr, command, rep)
		return ExitDenied
	default:
		directionReplyError(stderr, command, rep)
		return ExitUnreachable
	}
}

func directionReplyError(stderr io.Writer, command string, rep nodeclient.DirectionReply) {
	why := rep.Error
	if why == "" {
		why = rep.Status
	}
	fmt.Fprintf(stderr, "personad %s: %s\n", command, why)
}
