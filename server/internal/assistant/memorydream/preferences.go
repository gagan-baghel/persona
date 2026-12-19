package memorydream

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/spaceborrow"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	ProgressKey   = "assistant.memory_dream"
	Interval      = 24 * time.Hour
	batchBytes    = 12000
	messageBytes  = 3000
	excerptSuffix = "\n[Message truncated]"
)

type target struct {
	machine, session, cwd, assistant string
}

type Snapshot = assistantwire.MemoryDreamSnapshot
type Page = assistantwire.MemoryDreamTranscriptPage

type PreferencesHost interface {
	Recent(context.Context, string, string) (Page, error)
	Memory(context.Context, string, string) (Snapshot, error)
	Generate(context.Context, string) (string, error)
	CanWrite(context.Context, string, string) bool
	Apply(context.Context, Run, Change, bool) (WriteState, error)
	Message(proto.Item) (string, bool)
	Nonce() string
	Log(string, ...any)
}

type Preferences struct {
	journal  Journal
	store    Store
	host     PreferencesHost
	evidence bool
}

func PreferencesOn(store Store, host PreferencesHost) Preferences {
	return Preferences{journal: At(store), store: store, host: host}
}

func (p Preferences) Run(ctx context.Context, machine, session, cwd, assistant string) {
	target := target{machine: machine, session: session, cwd: cwd, assistant: assistant}
	var progress Progress
	if _, err := p.store.Setting(ctx, ProgressKey, &progress); err != nil {
		p.host.Log("memory dreaming: read progress: %v", err)
		return
	}
	wait := func(reason assistantwire.MemoryDreamReason, next time.Time) {
		if err := p.journal.Wait(ctx, reason, next); err != nil {
			p.host.Log("memory dreaming: save waiting state: %v", err)
		}
	}
	if next := progress.CheckedAt.Add(Interval); time.Now().Before(next) {
		wait(assistantwire.MemoryDreamReasonDailyLimit, next)
		return
	}
	if progress.Machine != target.machine || progress.Session != target.session {
		progress.Seq, progress.History = 0, ""
	}
	page, err := p.host.Recent(ctx, machine, session)
	if err != nil {
		wait(assistantwire.MemoryDreamReasonComputerOffline, time.Time{})
		return
	}
	if page.History != "" {
		if progress.History != "" && progress.History != page.History {
			progress.Seq = 0
		}
		progress.History = page.History
	}
	// A turn that holds a private space's one-time borrow is never distilled (spaceborrow, #29609).
	batch := collectMessages(spaceborrow.Without(session, page.Items), progress.Seq, p.host.Message)
	messages, sources, seq := batch.messages, batch.ids, batch.seq
	if len(messages) == 0 {
		wait(assistantwire.MemoryDreamReasonNoInput, time.Time{})
		return
	}
	snapshot, err := p.host.Memory(ctx, machine, cwd)
	if err != nil {
		wait(assistantwire.MemoryDreamReasonMemory, time.Time{})
		return
	}
	if !snapshot.Transactional || snapshot.Revision == "" {
		wait(assistantwire.MemoryDreamReasonComputerUpdate, time.Time{})
		return
	}
	if !p.host.CanWrite(ctx, machine, session) {
		return
	}

	progress.Machine, progress.Session, progress.CheckedAt = target.machine, target.session, time.Now().UTC()
	run, err := p.journal.Begin(ctx, assistantwire.MemoryDreamKindPreferences, progress.CheckedAt, p.host.Nonce())
	if err != nil {
		if !errors.Is(err, ErrActive) {
			p.host.Log("memory dreaming: begin run: %v", err)
		}
		return
	}
	finish := func(state assistantwire.MemoryDreamState, reason assistantwire.MemoryDreamReason) {
		// A timed-out model still has a terminal status. The database lease continues to fence retired managers.
		save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		var checkpoint Checkpoint
		if state != assistantwire.MemoryDreamStateFailed {
			checkpoint = PreferenceCheckpoint
		}
		if err := p.journal.Finish(save, run, state, reason, time.Now(), checkpoint); err != nil {
			p.host.Log("memory dreaming: finish run: %v", err)
		}
	}
	if err := p.store.PutSetting(ctx, ProgressKey, progress); err != nil {
		p.host.Log("memory dreaming: save progress: %v", err)
		finish(assistantwire.MemoryDreamStateFailed, assistantwire.MemoryDreamReasonMemory)
		return
	}
	wait(assistantwire.MemoryDreamReasonDailyLimit, progress.CheckedAt.Add(Interval))
	var body string
	var evidenceIDs []string
	if p.evidence {
		body, evidenceIDs, err = p.generateEvidence(ctx, batch, snapshot)
	} else {
		input, _ := json.Marshal(struct {
			Current  *string  `json:"current_note"`
			Index    string   `json:"memory_index"`
			Messages []string `json:"user_messages"`
		}{snapshot.Note, snapshot.Index, messages})
		body, err = p.host.Generate(ctx, string(input))
	}
	body = strings.TrimSpace(body)
	if err != nil || len(body) > 4000 || strings.ContainsRune(body, 0) {
		finish(assistantwire.MemoryDreamStateFailed, assistantwire.MemoryDreamReasonModel)
		return
	}
	if !p.host.CanWrite(ctx, machine, session) {
		finish(assistantwire.MemoryDreamStateFailed, assistantwire.MemoryDreamReasonInterrupted)
		return
	}
	progress.Seq = seq
	change := Change{Progress: &progress, Cwd: target.cwd, Revision: snapshot.Revision}
	if p.evidence {
		evidence := assistantwire.MemoryDreamPreferenceEvidenceSummary{
			Status: assistantwire.MemoryDreamPreferenceEvidenceStatusUnavailable,
			RunID:  run.ID,
		}
		if body != "" && len(evidenceIDs) > 0 {
			evidence.Status = assistantwire.MemoryDreamPreferenceEvidenceStatusVerified
			evidence.SourceMessageCount = len(evidenceIDs)
		}
		change.PreferenceEvidence = &evidence
	}
	if body != "" {
		change.Before, change.After = snapshot.Body, body
		change.Summary = Summary(change.Before, change.After)
		change.Sources = conversationSources(target, sources)
		if p.evidence {
			change.Sources = conversationSources(target, evidenceIDs)
		}
	}
	if err := p.journal.Prepare(ctx, run, change); err != nil {
		p.host.Log("memory dreaming: record write intent: %v", err)
		return
	}
	if change.After == "" {
		finish(assistantwire.MemoryDreamStateNoChange, "")
		return
	}
	// Once the journal commits, never run the model again for this operation. A lost reply is reconciled by ID.
	state, err := p.host.Apply(ctx, run, change, !p.host.CanWrite(ctx, machine, session))
	if err != nil {
		p.host.Log("memory dreaming: awaiting write receipt: %v", err)
		return
	}
	finish(Outcome(state))
}

func PreferenceCheckpoint(_ context.Context, run Run) (string, any, error) {
	if run.Change != nil && run.Change.Progress != nil {
		return ProgressKey, *run.Change.Progress, nil
	}
	return "", nil, nil
}

func Outcome(state WriteState) (assistantwire.MemoryDreamState, assistantwire.MemoryDreamReason) {
	switch state {
	case Applied:
		return assistantwire.MemoryDreamStateChanged, ""
	case Unchanged:
		return assistantwire.MemoryDreamStateNoChange, ""
	case Conflict:
		return assistantwire.MemoryDreamStateFailed, assistantwire.MemoryDreamReasonChangedElsewhere
	default:
		return assistantwire.MemoryDreamStateFailed, assistantwire.MemoryDreamReasonInterrupted
	}
}

func Messages(items []proto.Item, after int, message func(proto.Item) (string, bool)) ([]string, []string, int) {
	batch := collectMessages(items, after, message)
	return batch.messages, batch.ids, batch.seq
}

func collectMessages(items []proto.Item, after int, message func(proto.Item) (string, bool)) preferenceMessageBatch {
	var batch preferenceMessageBatch
	seq, groupSeq, left := after, after, batchBytes
	for _, it := range items {
		if it.Seq <= after || it.Role != "user" || it.FullSize > 0 || it.Wake || it.Source != nil || it.Task != nil || it.Compact != nil || it.ToolUseID != "" {
			continue
		}
		text, ok := message(it)
		if !ok {
			continue
		}
		original := text
		if len(text) > messageBytes {
			text = clip(text, messageBytes-len(excerptSuffix)) + excerptSuffix
		}
		// The checkpoint cannot skip a sequence group that would not fit in this pass.
		if it.Seq != groupSeq && (left <= 0 || len(text) > left) {
			break
		}
		batch.messages = append(batch.messages, text)
		batch.sources = append(batch.sources, preferenceSourceMessage{ID: it.ID, Text: text, original: original})
		if it.ID != "" && len(batch.ids) < 8 {
			batch.ids = append(batch.ids, it.ID)
		}
		seq, groupSeq = max(seq, it.Seq), it.Seq
		left -= len(text)
	}
	batch.seq = seq
	return batch
}

func clip(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	for !utf8.RuneStart(text[maxBytes]) {
		maxBytes--
	}
	return text[:maxBytes]
}

func conversationSources(target target, ids []string) []assistantwire.MemoryDreamSource {
	link := deeplink.ConversationOf(target.session, target.machine, target.assistant)
	if len(ids) == 0 {
		return []assistantwire.MemoryDreamSource{{Href: link, Kind: assistantwire.MemoryDreamSourceKindConversation}}
	}
	sources := make([]assistantwire.MemoryDreamSource, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if !seen[id] {
			sources = append(sources, assistantwire.MemoryDreamSource{Href: deeplink.At(link, id), Kind: assistantwire.MemoryDreamSourceKindMessage})
			seen[id] = true
		}
	}
	return sources
}

// Summary uses the first new line in the already validated result without asking another model.
func Summary(before, after string) string {
	old := map[string]bool{}
	for line := range strings.SplitSeq(before, "\n") {
		old[strings.TrimSpace(line)] = true
	}
	for line := range strings.SplitSeq(after, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !old[line] {
			return clip(line, 156)
		}
	}
	return ""
}
