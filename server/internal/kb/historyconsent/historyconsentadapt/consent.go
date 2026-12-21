package historyconsentadapt

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/kb/historyconsent"
)

// ReadOf builds the core Read of a selection read plan's plain parts (the kb.ReadPlan fields the host computed).
// mentionContext is the mentions rule's window on each side of a mention anchor (zero: the anchor alone);
// ignoreBotSenders is the mentions rule's bot/agent sender filter (false: every reported mention counts, the
// historical and old-record default).
func ReadOf(read, whole, personal, mine, mentions bool, context, mentionContext, days int, ignoreBotSenders bool) historyconsent.Read {
	present := mustValue(historyconsent.ParseFlag(read))
	isWhole := mustValue(historyconsent.ParseFlag(whole))
	isPersonal := mustValue(historyconsent.ParseFlag(personal))
	isMine := mustValue(historyconsent.ParseFlag(mine))
	isMentions := mustValue(historyconsent.ParseFlag(mentions))
	ignoreBots := mustValue(historyconsent.ParseFlag(ignoreBotSenders))
	ctx := mustValue(historyconsent.ParseCount(context))
	mentionCtx := mustValue(historyconsent.ParseCount(mentionContext))
	horizon := mustValue(historyconsent.ParseDays(days))
	readOut := historyconsent.NewReadBuilder().
		Present(present).Whole(isWhole).Personal(isPersonal).Mine(isMine).Mentions(isMentions).
		Context(ctx).MentionContext(mentionCtx).IgnoreBotSenders(ignoreBots).Days(horizon).Build()
	r := mustValue(readOut)
	return r
}

// ChatID parses a source-local chat id for a command payload.
func ChatID(raw string) historyconsent.ChatID {
	id := mustValue(historyconsent.ParseChatID(raw))
	return id
}

// SourceID parses a source/connector id for a fresh plan.
func SourceID(raw string) historyconsent.SourceID {
	id := mustValue(historyconsent.ParseSourceID(raw))
	return id
}

// RegenerateCommand maps the connector's listed chats to the consent regenerate command at at. Unknown kind words
// stay as they are; the selection facts normalize them to the group kind at the host boundary.
func RegenerateCommand(chats []connectorwire.HistoryChat, at instant.Instant) historyconsent.Command {
	list := make([]historyconsent.PlanChat, 0, len(chats))
	for _, c := range chats {
		if c.ID == "" {
			continue
		}
		id := ChatID(c.ID)
		name := mustValue(historyconsent.ParseChatName(c.Name))
		kind := mustValue(historyconsent.ParseChatKind(c.Kind))
		muted := mustValue(historyconsent.ParseFlag(c.Muted))
		collapsed := mustValue(historyconsent.ParseFlag(c.Collapsed))
		done := mustValue(historyconsent.ParseFlag(c.Done))
		bot := mustValue(historyconsent.ParseFlag(c.Bot))
		estimate := mustValue(historyconsent.ParseCount(max(c.Estimate, 0)))
		filedAs := mustValue(historyconsent.ParseFiling(c.Source))
		chatOut := historyconsent.NewPlanChatBuilder(id).
			Name(name).Kind(kind).Muted(muted).Collapsed(collapsed).Done(done).Bot(bot).
			Estimate(estimate).FiledAs(filedAs).Build()
		chat := mustValue(chatOut)
		list = append(list, chat)
	}
	return historyconsent.NewRegenerateCommand(list, at)
}

// DiscoveryCommand limits consent inheritance to chats added by this refresh.
func DiscoveryCommand(prior int, defaults historyconsent.CurrentReads) historyconsent.Command {
	return historyconsent.NewDiscoveryCommand(mustValue(historyconsent.ParseCount(prior)), defaults)
}

// ApproveCommand builds the approval command for the current reads at at.
func ApproveCommand(reads historyconsent.CurrentReads, at instant.Instant) historyconsent.Command {
	return historyconsent.NewApproveCommand(reads, at)
}

// WideningView runs the slice's widening comparison and returns the plain projection the driver's messages and the
// provider checkpoint gate use.
func WideningView(p historyconsent.Plan, now historyconsent.CurrentReads) assistantwire.KBHistoryWidening {
	v := &wideningView{}
	p.VisitWidening(now, v)
	return assistantwire.KBHistoryWidening{
		Changed:  v.count.Wire() > 0 || v.unlisted.Wire(),
		Count:    v.count.Wire(),
		Unlisted: v.unlisted.Wire(),
	}
}

type wideningView struct {
	count    historyconsent.Count
	unlisted historyconsent.Flag
}

func (v *wideningView) VisitWideningCount(c historyconsent.Count)   { v.count = c }
func (v *wideningView) VisitWideningUnlisted(f historyconsent.Flag) { v.unlisted = f }

// ReadStop reads the STOP record as an option: none when no STOP file exists. A file that cannot be read or is not
// JSON stops the import all the same and reads as a stop_file reason (a STOP written by hand as plain words keeps
// those words as its text, clipped).
func ReadStop(data string) (opt.Option[assistantwire.KBHistoryStop], error) {
	raw, err := os.ReadFile(stopPath(data))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return opt.None[assistantwire.KBHistoryStop](), nil
		}
		// An unreadable STOP is still a STOP: the old reader returned the synthesized reason without an error.
		return opt.Some(assistantwire.KBHistoryStop{Code: "stop_file"}), nil
	}
	var sr stopRecord
	if err := json.Unmarshal(raw, &sr); err != nil {
		return opt.Some(assistantwire.KBHistoryStop{Code: "stop_file", Text: clipWords(string(raw))}), nil
	}
	if sr.Code == "" {
		sr.Code = "stop_file"
	}
	return opt.Some(toStopView(sr)), nil
}

// WriteStop writes the STOP record atomically in the pre-K2 JSON shape.
func WriteStop(data string, st assistantwire.KBHistoryStop) error {
	return writeJSON(stopPath(data), fromStopView(st))
}

// RemoveStop removes the STOP file; absence is not an error (resume).
func RemoveStop(data string) error {
	if err := os.Remove(stopPath(data)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func toStopView(s stopRecord) assistantwire.KBHistoryStop {
	return assistantwire.KBHistoryStop{
		At:     s.At,
		Code:   s.Code,
		Args:   s.Args,
		Text:   s.Text,
		By:     s.By,
		Source: s.Source,
	}
}

func fromStopView(s assistantwire.KBHistoryStop) stopRecord {
	return stopRecord{
		At:     s.At,
		Code:   s.Code,
		Args:   s.Args,
		Text:   s.Text,
		By:     s.By,
		Source: s.Source,
	}
}
