package kb

import (
	"cmp"
	"errors"
	"iter"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/kb/historyconsent"
	"github.com/nwverse/persona/server/internal/kb/historyconsent/historyconsentadapt"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// HistoryPlan is the host's snapshot of a source listing and its approval.
// The driver can enumerate chats, but only the consent domain can change
// which reads the owner approved.
type HistoryPlan struct {
	record   historyconsentadapt.Record
	appended int // Staged listing suffix. Never restored from disk.
}

func NewHistoryPlan(source string) *HistoryPlan {
	return &HistoryPlan{record: historyconsentadapt.Record{Source: source}}
}

func LoadHistoryPlan(data, source string) (*HistoryPlan, bool, error) {
	o, err := historyconsentadapt.LoadRecord(data, source)
	if err != nil || o.IsNone() {
		return nil, false, err
	}
	var p HistoryPlan
	o.Match(func(r historyconsentadapt.Record) { p.record = r }, func() {})
	return &p, true, nil
}

func (p HistoryPlan) Source() string         { return p.record.Source }
func (p HistoryPlan) GeneratedAt() time.Time { return p.record.GeneratedAt }
func (p HistoryPlan) ChatCount() int         { return len(p.record.Chats) }

func (p HistoryPlan) ApprovedAt() *time.Time {
	if at := p.record.ApprovedAt; at != nil {
		approved := *at
		return &approved
	}
	return nil
}

// Chats preserves the connector's raw filing. HistoryChatFacts resolves an
// omitted filing to the connector for selection and archive lookups.
func (p HistoryPlan) Chats() iter.Seq[connectorwire.HistoryChat] {
	return func(yield func(connectorwire.HistoryChat) bool) {
		for _, c := range p.record.Chats {
			if !yield(connectorwire.HistoryChat{ID: c.ID, Name: c.Name, Kind: c.Kind, Muted: c.Muted,
				Collapsed: c.Collapsed, Done: c.Done, Bot: c.Bot, Estimate: c.Estimate, Source: c.FiledAs}) {
				return
			}
		}
	}
}

func (e *Engine) HistorySelection() (*Selection, Retention) {
	s := e.selection()
	if s == nil {
		d := Defaults()
		s = &d
	}
	return s, e.Retention()
}

// HistoryUnlisted marks a chat found by search outside the source listing.
const HistoryUnlisted = "unlisted"

func HistoryChatFacts(connector string, c connectorwire.HistoryChat) ChatFacts {
	return ChatFacts{Source: cmp.Or(c.Source, connector), ID: c.ID, Kind: c.Kind, ChatDomain: true,
		Bot: c.Bot, Muted: c.Muted, Collapsed: c.Collapsed, Done: c.Done}
}

// HistoryNeed is the same capped read for the listing, approval, import and
// checkpoint, including the independent per-connector history rules.
func (s *Selection) HistoryNeed(ret Retention, connector string, c ChatFacts) ReadPlan {
	r := s.HistoryReadChat(ret, connector, c)
	if !r.Read {
		return ReadPlan{}
	}
	if back := s.BackDays(connector); back > 0 && back < r.Days {
		r.Days = back
	}
	return r
}

func consentRead(r ReadPlan) historyconsent.Read {
	return historyconsentadapt.ReadOf(r.Read, r.Whole, r.Personal, r.Mine, r.Mentions,
		r.Context, r.MentionContext, r.Days, r.IgnoreBotSenders)
}

func (p HistoryPlan) currentReads(sel *Selection, ret Retention) historyconsent.CurrentReads {
	read := func(c connectorwire.HistoryChat) historyconsent.Read {
		return consentRead(sel.HistoryNeed(ret, p.Source(), HistoryChatFacts(p.Source(), c)))
	}
	items := make([]historyconsent.ChatRead, 0, p.ChatCount())
	for c := range p.Chats() {
		items = append(items, historyconsent.NewChatRead(historyconsentadapt.ChatID(c.ID), read(c)))
	}
	return historyconsent.NewCurrentReads(items, read(connectorwire.HistoryChat{Kind: HistoryUnlisted}))
}

func (p *HistoryPlan) apply(cmd historyconsent.Command) error {
	rec, err := historyconsentadapt.Apply(p.record, cmd)
	if err == nil {
		p.record = rec
	}
	return err
}

// Regenerate stages a listing for Review, which saves the refreshed plan
// and any resulting withdrawal together.
func (p *HistoryPlan) Regenerate(chats []connectorwire.HistoryChat, now time.Time) error {
	before := p.ChatCount()
	if err := p.apply(historyconsentadapt.RegenerateCommand(chats, instant.At(now))); err != nil {
		return err
	}
	p.appended += p.ChatCount() - before
	return nil
}

// Evaluate only the final overlay, under the same selection as the widening check.
func (p HistoryPlan) discoveryReads(prior int, sel *Selection, ret Retention) historyconsent.CurrentReads {
	var defaults []historyconsent.ChatRead
	for c := range p.Chats() {
		if prior > 0 {
			prior--
			continue
		}
		facts := HistoryChatFacts(p.Source(), c)
		if facts.Source != p.Source() || sel.Item(facts.Source, ItemChat, c.ID) != nil {
			continue
		}
		need := sel.HistoryNeed(ret, p.Source(), facts)
		if need.Read {
			defaults = append(defaults, historyconsent.NewChatRead(historyconsentadapt.ChatID(c.ID), consentRead(need)))
		}
	}
	var none historyconsent.Read
	return historyconsent.NewCurrentReads(defaults, none)
}

// RecordChats persists a connector listing without granting access to new
// chats. The driver rechecks consent before its next source call.
func (p *HistoryPlan) RecordChats(data string, chats []connectorwire.HistoryChat, now time.Time) error {
	if err := p.Regenerate(chats, now); err != nil {
		return err
	}
	return p.save(data)
}

func (p *HistoryPlan) save(data string) error {
	if err := historyconsentadapt.SaveRecord(data, p.record); err != nil {
		return err
	}
	p.appended = 0
	return nil
}

var (
	ErrHistoryNotApproved          = kbwire.ErrHistoryNotApproved
	ErrHistorySelectionUnavailable = kbwire.ErrHistorySelectionUnavailable
)

// ApproveHistory records only the engine's current selection. Return the same
// snapshot for requeuing deferred reads before the caller clears STOP.
func (e *Engine) ApproveHistory(p *HistoryPlan, now time.Time) (*Selection, Retention, error) {
	sel, ret := e.HistorySelection()
	if sel.Stopgap() {
		return nil, Retention{}, ErrHistorySelectionUnavailable
	}
	if err := p.apply(historyconsentadapt.ApproveCommand(p.currentReads(sel, ret), instant.At(now))); err != nil {
		return nil, Retention{}, err
	}
	return sel, ret, p.save(e.Store.Dir)
}

// Check evaluates consent without changing the file. Status and provider
// queries must never revoke an approval or accept a stopgap selection.
func (p HistoryPlan) Check(sel *Selection, ret Retention) (assistantwire.KBHistoryWidening, error) {
	if p.record.ApprovedAt == nil {
		return assistantwire.KBHistoryWidening{}, ErrHistoryNotApproved
	}
	if sel.Stopgap() {
		return assistantwire.KBHistoryWidening{}, ErrHistorySelectionUnavailable
	}
	plan, err := historyconsentadapt.RestorePlan(p.record)
	if err != nil {
		return assistantwire.KBHistoryWidening{}, err
	}
	return historyconsentadapt.WideningView(plan, p.currentReads(sel, ret)), nil
}

// RevokeIfWidened persists a withdrawal before reporting it to the driver.
// An unlisted-only widening still needs a notice and a fresh approval.
func (p *HistoryPlan) RevokeIfWidened(data string, sel *Selection, ret Retention) (int, error) {
	w, err := p.Check(sel, ret)
	if err != nil || !w.Changed {
		return 0, err
	}
	if err := p.apply(historyconsent.CommandRevoke()); err != nil {
		return 0, err
	}
	if err := p.save(data); err != nil {
		return 0, err
	}
	return max(w.Count, 1), nil
}

// Review applies selection edits to an existing listing, or saves a refreshed
// listing and any withdrawal in a single write. An unapproved plan can still
// be listed. A stopgap never changes an approval.
func (p *HistoryPlan) Review(data string, sel *Selection, ret Retention, refreshed bool) (int, error) {
	if sel.Stopgap() {
		return 0, ErrHistorySelectionUnavailable
	}
	// Work on a candidate so failed writes leave no inherited or revoked
	// approvals on the caller's plan. Domain transitions replace the record.
	candidate := *p
	if refreshed && p.appended > 0 && p.record.ApprovedAt != nil {
		prior := p.ChatCount() - p.appended
		if err := candidate.apply(historyconsentadapt.DiscoveryCommand(prior, p.discoveryReads(prior, sel, ret))); err != nil {
			return 0, err
		}
	}
	n, err := candidate.RevokeIfWidened(data, sel, ret)
	if err != nil && !errors.Is(err, ErrHistoryNotApproved) {
		return 0, err
	}
	if n == 0 && refreshed {
		if err := candidate.save(data); err != nil {
			return 0, err
		}
	}
	*p = candidate
	return n, nil
}

// ApprovedChat requires an unambiguous archive identity and an explicit
// approval for this chat, even when the unlisted group was approved.
func (p HistoryPlan) ApprovedChat(sel *Selection, ret Retention, chatID string, archived *Chat) (ChatFacts, ReadPlan, bool) {
	if w, err := p.Check(sel, ret); err != nil || w.Changed {
		return ChatFacts{}, ReadPlan{}, false
	}
	var matched ChatFacts
	for c := range p.Chats() {
		f := HistoryChatFacts(p.Source(), c)
		if ChatID(f.Source, f.ID) == chatID {
			if matched.ID != "" || f.ID == "" {
				return ChatFacts{}, ReadPlan{}, false
			}
			matched = f
		}
	}
	// An old checkpoint may have only a normalized path. Do not hand its
	// cursor or progress to a different raw chat that shares the path.
	if archived != nil && (archived.ID != chatID || archived.Source != matched.Source || archived.SourceID != matched.ID ||
		archived.Connector != p.Source() && !(archived.Connector == "" && matched.Source == p.Source())) {
		return ChatFacts{}, ReadPlan{}, false
	}
	approved, ok := p.record.Approved[matched.ID]
	if matched.ID == "" || !ok {
		return ChatFacts{}, ReadPlan{}, false
	}
	need := sel.HistoryNeed(ret, p.Source(), matched)
	return matched, need, need.Read && !consentRead(need).Wider(consentRead(ReadPlan(approved)))
}

func ReadHistoryStop(data string) (assistantwire.KBHistoryStop, bool) {
	v, err := historyconsentadapt.ReadStop(data)
	if err != nil {
		return assistantwire.KBHistoryStop{Code: "stop_file"}, true
	}
	var stop assistantwire.KBHistoryStop
	v.Match(func(s assistantwire.KBHistoryStop) { stop = s }, func() {})
	return stop, !v.IsNone()
}

func WriteHistoryStop(data string, stop assistantwire.KBHistoryStop) error {
	return historyconsentadapt.WriteStop(data, stop)
}

func RemoveHistoryStop(data string) error {
	return historyconsentadapt.RemoveStop(data)
}
