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
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	quietSendCallTimeout = 30 * time.Second
	quietSendStdinMax    = 64 << 10 // 64 KiB read guard before rune check
	quietSendTextMost    = 4000     // runes, matching manager limit
	quietSendUsage       = "scriptcli-quiet_send.usage"
)

// QuietSend runs `personad quiet-send` and returns its exit code.
func QuietSend(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return Default().QuietSend(ctx, args, stdin, stdout, stderr)
}

// QuietSend posts a quiet bookkeeping note into an assistant conversation through one local node.sock request
// without waking the model. Passing `--text -` reads the message body from stdin (bounded to quietSendTextMost runes).
func (r Runner) QuietSend(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	lang := i18n.Terminal()
	fs := newFlags("quiet-send")
	text := fs.String("text", "", "")
	fromTitle := fs.String("from-title", "", "")
	fromMachine := fs.String("from-machine", "", "")
	fromSession := fs.String("from-session", "", "")
	idempotencyKey := fs.String("idempotency-key", "", "")
	pos, err := split(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(stdout, i18n.T(lang, quietSendUsage))
		return ExitOK
	}
	if err != nil {
		return quietSendUsageError(stderr, lang, "invalid_flags", i18n.Args{"reason": err.Error()})
	}
	if len(pos) != 1 || strings.TrimSpace(pos[0]) == "" {
		return quietSendUsageError(stderr, lang, "id_required", nil)
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if !set["text"] {
		return quietSendUsageError(stderr, lang, "text_required", nil)
	}
	body := *text
	if body == "-" {
		if stdin == nil {
			return quietSendUsageError(stderr, lang, "text_required", nil)
		}
		raw, rerr := io.ReadAll(io.LimitReader(stdin, quietSendStdinMax+1))
		if rerr != nil {
			fmt.Fprintf(stderr, "personad quiet-send: %v\n", rerr)
			return ExitUsage
		}
		if len(raw) > quietSendStdinMax {
			return quietSendUsageError(stderr, lang, "text_too_long", nil)
		}
		body = string(raw)
	}
	if strings.TrimSpace(body) == "" {
		return quietSendUsageError(stderr, lang, "text_required", nil)
	}
	if utf8.RuneCountInString(strings.TrimSpace(body)) > quietSendTextMost {
		return quietSendUsageError(stderr, lang, "text_too_long", nil)
	}
	if set["from-machine"] != set["from-session"] || set["from-machine"] && (strings.TrimSpace(*fromMachine) == "" || strings.TrimSpace(*fromSession) == "") {
		return quietSendUsageError(stderr, lang, "from_session_pair", nil)
	}
	req := assistantwire.QuietSendRequest{
		ConversationID: wireids.ConversationID(strings.TrimSpace(pos[0])),
		Text:           body,
		FromTitle:      *fromTitle,
		FromMachineID:  wireids.MachineID(strings.TrimSpace(*fromMachine)),
		FromSessionID:  wireids.SessionID(strings.TrimSpace(*fromSession)),
		IdempotencyKey: strings.TrimSpace(*idempotencyKey),
	}
	return r.quietSendCall(ctx, stdout, stderr, func(ctx context.Context) (assistantwire.QuietSendReply, error) {
		return nodeclient.QuietSendNode(ctx, r.Dial, req)
	})
}

func quietSendUsageError(stderr io.Writer, lang i18n.Lang, message string, args i18n.Args) int {
	fmt.Fprintf(stderr, "personad quiet-send: %s\n%s\n", i18n.T(lang, "scriptcli-quiet_send."+message, args), i18n.T(lang, quietSendUsage))
	return ExitUsage
}

func (r Runner) quietSendCall(ctx context.Context, stdout, stderr io.Writer, call func(context.Context) (assistantwire.QuietSendReply, error)) int {
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, quietSendCallTimeout)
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
		fmt.Fprintf(stderr, "personad quiet-send: %s\n", why)
		return ExitUnreachable
	}
	switch rep.Status {
	case assistantwire.QuietSendOK:
		out, err := json.Marshal(assistantwire.QuietMessageReceipt{
			Kept:           rep.Kept,
			Deduplicated:   rep.Deduplicated,
			ConversationID: rep.ConversationID,
			QueuedCount:    rep.QueuedCount,
			ExpiresAt:      rep.ExpiresAt,
		})
		if err != nil {
			fmt.Fprintf(stderr, "personad quiet-send: %v\n", err)
			return ExitUnreachable
		}
		_, _ = stdout.Write(append(out, '\n'))
		return ExitOK
	case assistantwire.QuietSendInvalid:
		quietSendReplyError(stderr, rep)
		return ExitUsage
	case assistantwire.QuietSendFailed:
		quietSendReplyError(stderr, rep)
		return ExitDenied
	default:
		quietSendReplyError(stderr, rep)
		return ExitUnreachable
	}
}

func quietSendReplyError(stderr io.Writer, rep assistantwire.QuietSendReply) {
	why := rep.Reason
	if why == "" {
		why = string(rep.Status)
	}
	if rep.Code != "" {
		fmt.Fprintf(stderr, "personad quiet-send: %s (%s)\n", why, rep.Code)
		return
	}
	fmt.Fprintf(stderr, "personad quiet-send: %s\n", why)
}
