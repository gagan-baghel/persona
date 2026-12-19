package kb

import (
	"context"
	"errors"
	"iter"
	"os"
	"reflect"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// HistoryAssets binds the driver to one archive. The manager supplies the
// live switch and source check, including when this engine is replaced.
func (e *Engine) HistoryAssets(active func(ctx context.Context, source string, media bool) bool) assistantwire.KBHistoryAssets {
	return historyAssets{e, active}
}

type historyAssets struct {
	e      *Engine
	active func(ctx context.Context, source string, media bool) bool
}

func (a historyAssets) DataDir() string              { return a.e.Store.Dir }
func (a historyAssets) ReadOnly() bool               { return a.e.Store.ReadOnly() }
func (a historyAssets) Indexed() bool                { return SearchIndexed && a.e.Store.SearchIndexReady() }
func (a historyAssets) Zone() *time.Location         { return a.e.Store.Zone() }
func (a historyAssets) CutoffFor(days int) time.Time { return a.e.CutoffFor(days) }
func (a historyAssets) ReadStop() (assistantwire.KBHistoryStop, bool) {
	return ReadHistoryStop(a.DataDir())
}
func (a historyAssets) WriteStop(st assistantwire.KBHistoryStop) error {
	return WriteHistoryStop(a.DataDir(), st)
}
func (a historyAssets) RemoveStop() error         { return RemoveHistoryStop(a.DataDir()) }
func (a historyAssets) HasArchive(id string) bool { _, ok := a.e.Store.Chat(id); return ok }
func (a historyAssets) HistoryState(id string) (HistoryState, bool, error) {
	return a.e.Store.HistoryState(id)
}
func (a historyAssets) PutHistoryState(id string, st HistoryState) error {
	if id != ChatID(st.Source, string(st.SourceID)) || st.SourceID == "" || st.Connector == "" {
		return ErrHistoryNotApproved
	}
	// A legacy record may lack the raw ID. Never replace a known different owner.
	old, ok, err := a.HistoryState(id)
	if err != nil {
		return err
	}
	if ok && (old.Source != st.Source || old.Connector != "" && old.Connector != st.Connector || old.SourceID != "" && old.SourceID != st.SourceID) {
		return ErrHistoryNotApproved
	}
	return a.e.Store.PutHistoryState(id, st)
}
func (a historyAssets) LoadPlan(source string) (assistantwire.KBHistoryPlan, bool, error) {
	p, ok, err := LoadHistoryPlan(a.DataDir(), source)
	if err != nil {
		return nil, false, err
	}
	if !ok {
		p = NewHistoryPlan(source)
	}
	if p.Source() != source {
		return nil, false, ErrHistoryNotApproved
	}
	return historyListing{a.e, p}, ok, nil
}

type historyListing struct {
	e *Engine
	p *HistoryPlan
}

func (l historyListing) Source() string                             { return l.p.Source() }
func (l historyListing) GeneratedAt() time.Time                     { return l.p.GeneratedAt() }
func (l historyListing) ApprovedAt() *time.Time                     { return l.p.ApprovedAt() }
func (l historyListing) ChatCount() int                             { return l.p.ChatCount() }
func (l historyListing) Chats() iter.Seq[connectorwire.HistoryChat] { return l.p.Chats() }
func (l historyListing) Regenerate(chats []connectorwire.HistoryChat, now time.Time) error {
	return l.p.Regenerate(chats, now)
}
func (l historyListing) RecordChats(chats []connectorwire.HistoryChat, now time.Time) error {
	return l.p.RecordChats(l.e.Store.Dir, chats, now)
}
func (l historyListing) Check() (assistantwire.KBHistoryWidening, error) {
	return l.p.Check(l.e.HistorySelection())
}
func (l historyListing) RevokeIfWidened() (int, error) {
	s, r := l.e.HistorySelection()
	return l.p.RevokeIfWidened(l.e.Store.Dir, s, r)
}
func (l historyListing) Review(refreshed bool) (int, error) {
	s, r := l.e.HistorySelection()
	return l.p.Review(l.e.Store.Dir, s, r, refreshed)
}
func (l historyListing) Approve(now time.Time) (assistantwire.KBHistoryRules, error) {
	s, r, err := l.e.ApproveHistory(l.p, now)
	return historyRules{s, r}, err
}

type historyRules struct {
	s   *Selection
	ret Retention
}

func (a historyAssets) Selection() assistantwire.KBHistoryRules {
	s, r := a.e.HistorySelection()
	return historyRules{s, r}
}
func (r historyRules) Stopgap() bool              { return r.s.Stopgap() }
func (r historyRules) BackDays(source string) int { return r.s.BackDays(source) }
func (r historyRules) Need(source string, c connectorwire.HistoryChat) ReadPlan {
	return r.s.HistoryNeed(r.ret, source, HistoryChatFacts(source, c))
}
func (r historyRules) Item(filing, id string) *assistantwire.KBHistoryItem {
	it := r.s.Item(filing, ItemChat, id)
	if it == nil {
		return nil
	}
	out := &assistantwire.KBHistoryItem{ID: assistantwire.KBSourceChatID(id), Read: it.Read, Store: it.Store}
	if it.Days != nil {
		d := *it.Days
		out.Days = &d
	}
	return out
}
func (r historyRules) Anchors(source, filing string) assistantwire.KBHistoryAnchors {
	v := r.s.HistoryView(source)
	rule := v.EffectiveMessageRule(filing, RuleMentions)
	return assistantwire.KBHistoryAnchors{
		Mine: v.MineContext(filing), Mentions: v.MentionContext(filing),
		Mention: func(m SourceMessage) bool { return v.MentionOwns(filing, MessageFactsOf(m)) },
		// A search hit may omit mention flags. Only explicit exclusions invalidate it.
		Excluded: func(m SourceMessage) bool {
			return rule.IgnoreBotSenders != nil && *rule.IgnoreBotSenders && SenderIsBot(m.SenderType) ||
				rule.IncludeAll != nil && !*rule.IncludeAll && m.MentionedAll && !m.Mentioned
		},
	}
}

func (a historyAssets) approved(ctx context.Context, r assistantwire.KBHistoryRead, media bool) (*HistoryPlan, *Selection, error) {
	if a.ReadOnly() || !a.active(ctx, r.Source, media) {
		return nil, nil, ErrHistoryNotApproved
	}
	p, ok, err := LoadHistoryPlan(a.DataDir(), r.Source)
	if err != nil || !ok || p.Source() != r.Source {
		return nil, nil, ErrHistoryNotApproved
	}
	sel, ret := a.e.HistorySelection()
	want := HistoryChatFacts(r.Source, r.Chat)
	id := ChatID(want.Source, want.ID)
	archived, _ := a.e.Store.Chat(id)
	facts, need, ok := p.ApprovedChat(sel, ret, id, archived)
	if !ok || facts != want {
		return nil, nil, ErrHistoryNotApproved
	}
	if need != r.Need {
		return nil, nil, kbwire.ErrHistoryReadChanged
	}
	return p, sel, nil
}

func (a historyAssets) Authorize(ctx context.Context, r assistantwire.KBHistoryRead) (time.Time, error) {
	p, _, err := a.approved(ctx, r, false)
	if err != nil {
		return time.Time{}, err
	}
	return p.GeneratedAt(), nil
}

func (a historyAssets) WriteHistory(ctx context.Context, r assistantwire.KBHistoryRead, msgs []SourceMessage, window assistantwire.KBHistoryWindow) (int, error) {
	p, sel, err := a.approved(ctx, r, window.Download != nil)
	if err != nil {
		return 0, err
	}
	facts := HistoryChatFacts(r.Source, r.Chat)
	chat := &Chat{Source: facts.Source, SourceID: facts.ID, Connector: r.Source, Kind: facts.Kind}
	for c := range p.Chats() {
		if c.ID == facts.ID {
			chat.Name = c.Name
			break
		}
	}
	if chat.Kind == HistoryUnlisted {
		chat.Kind = connectorwire.HistoryKindGroup
	}
	view := sel.HistoryView(r.Source)
	opt := HistoryWrite{Mode: HistoryAnchor, Chat: &facts, Selection: &view, NearMine: window.NearMine, NearMention: window.NearMention}
	if r.Need.Whole {
		opt.Mode = HistoryFull
	}
	// BackDays can be shorter than any of the retention rules. A caller
	// cannot bypass that cap by submitting an older page or buffered ring.
	cut := a.CutoffFor(r.Need.Days)
	var kept []SourceMessage
	for _, m := range msgs {
		if !m.At.Before(cut) {
			kept = append(kept, m)
		}
	}
	if window.Download != nil {
		opt.Download = func(ctx context.Context, ref, dst string) error {
			m, err := window.Download(ctx, ref)
			// A download can outlive the approval or the selection that allowed the image.
			current, now, check := a.approved(ctx, r, true)
			if check != nil {
				return check
			}
			if !p.GeneratedAt().Equal(current.GeneratedAt()) || !reflect.DeepEqual(sel, now) {
				return ErrHistoryNotApproved
			}
			if err != nil {
				return err
			}
			if !assistantwire.HistoryImageAllowed(m) {
				return errors.New("invalid history image")
			}
			return os.WriteFile(dst, m.Data, 0600)
		}
	}
	return a.e.WriteHistory(ctx, chat, kept, opt)
}
