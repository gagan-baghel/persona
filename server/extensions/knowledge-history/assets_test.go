package kbhistory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/history"
	"github.com/nwverse/persona/sdk/go/textfmt"
)

// The driver tests vary the read horizon, window sizes and per-chat overrides.
// Keep these inputs separate from the host's real selection document.
type testSelection struct {
	Messages    testMessageRules
	History     map[string]testHistorySelection
	Items       map[string]testSelectionItem
	Unavailable bool
}
type testMessageRules struct {
	Rules   map[string]testMessageRule
	Sources map[string]map[string]testMessageRule
}
type testMessageRule struct {
	On                           bool
	Context, Days                *int
	IncludeAll, IgnoreBotSenders *bool
}
type testHistorySelection struct {
	BackDays *int
	Messages *testMessageRules
}
type testSelectionItem struct {
	Source, ID  string
	Read, Store bool
	Days        *int
}

func testDefaults() testSelection {
	return testSelection{History: map[string]testHistorySelection{}, Items: map[string]testSelectionItem{}, Messages: testMessageRules{Rules: map[string]testMessageRule{
		"mine": {On: true, Context: intPtr(50)}, "mentions": {On: true, IncludeAll: boolPtr(true)}, "dm": {On: true},
	}}}
}
func (s testSelection) Clone() testSelection {
	var x testSelection
	b, _ := json.Marshal(s)
	if err := json.Unmarshal(b, &x); err != nil {
		panic(err)
	}
	return x
}
func (s *testSelection) Stopgap() bool                { return s.Unavailable }
func (s *testSelection) SetItem(it testSelectionItem) { s.Items[archiveID(it.Source, it.ID)] = it }
func (s *testSelection) RemoveItem(source, id string) { delete(s.Items, archiveID(source, id)) }
func (s *testSelection) Item(source, id string) *history.KBHistoryItem {
	it, ok := s.Items[archiveID(source, id)]
	if !ok {
		return nil
	}
	return &history.KBHistoryItem{ID: history.KBSourceChatID(id), Read: it.Read, Store: it.Store, Days: it.Days}
}
func (s *testSelection) BackDays(source string) int { return intValue(s.History[source].BackDays, 0) }
func intValue(n *int, def int) int {
	if n != nil {
		return *n
	}
	return def
}
func (s *testSelection) rule(source, filing, key string) testMessageRule {
	v := s.Messages
	if h := s.History[source].Messages; h != nil {
		v = *h
	}
	if r, ok := v.Sources[filing][key]; ok {
		return r
	}
	return v.Rules[key]
}
func (s *testSelection) Anchors(source, filing string) history.KBHistoryAnchors {
	mine := s.rule(source, filing, "mine")
	mention := s.rule(source, filing, "mentions")
	var r history.KBHistoryAnchors
	if mine.On {
		r.Mine = intValue(mine.Context, 50)
	}
	if mention.On {
		r.Mentions = intValue(mention.Context, 0)
	}
	r.Excluded = func(m history.SourceMessage) bool {
		sender := strings.ToLower(strings.TrimSpace(string(m.SenderType)))
		return mention.IgnoreBotSenders != nil && *mention.IgnoreBotSenders && (sender == "agent" || sender == "bot") || mention.IncludeAll != nil && !*mention.IncludeAll && m.MentionedAll && !m.Mentioned
	}
	r.Mention = func(m history.SourceMessage) bool { return !r.Excluded(m) && (m.Mentioned || m.MentionedAll) }
	return r
}
func (s *testSelection) Need(source string, c history.HistoryChat) history.ReadPlan {
	filing := cmp.Or(c.Source, source)
	item := s.Item(filing, c.ID)
	if item != nil && !item.Read {
		return history.ReadPlan{}
	}
	mine, mention := s.rule(source, filing, "mine"), s.rule(source, filing, "mentions")
	kind := c.Kind
	if kind != "dm" {
		kind = "group"
	}
	plain := s.rule(source, filing, kind)
	whole := plain.On && !c.Bot
	days := 0
	if item != nil {
		whole = item.Store
	}
	if whole {
		days = intValue(plain.Days, 3650)
	}
	if mine.On {
		days = max(days, intValue(mine.Days, 3650))
	}
	if mention.On {
		days = max(days, intValue(mention.Days, 3650))
	}
	if item != nil && item.Store && item.Days != nil {
		days = *item.Days
	}
	if back := s.BackDays(source); back > 0 {
		days = min(days, back)
	}
	if whole {
		return history.ReadPlan{Whole: true, Read: true, Days: days}
	}
	if !mine.On && !mention.On {
		return history.ReadPlan{}
	}
	a := s.Anchors(source, filing)
	return history.ReadPlan{Read: true, Personal: true, Mine: mine.On, Mentions: mention.On, Context: a.Mine, MentionContext: a.Mentions, IgnoreBotSenders: mention.IgnoreBotSenders != nil && *mention.IgnoreBotSenders, Days: days}
}

// Persist the fixture plan, STOP and checkpoint so restart and failed-rename
// tests still exercise real filesystem errors. The host tests cover their codecs.
type testAssets struct {
	writeError             func(context.Context) error
	indexed                bool
	dir                    string
	rules                  func() *testSelection
	chats                  map[string]*testChat
	AttachmentDaysBySource map[string]int
}

func historyBackupDir(data string) string {
	return filepath.Join(filepath.Dir(data), "backups")
}

func (a *testAssets) Backup(time.Time) (string, error) {
	dir := historyBackupDir(a.dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, fmt.Sprintf("kb-%d.tar.gz", len(files)))
	return path, os.WriteFile(path, nil, 0600)
}

func (a *testAssets) DataDir() string      { return a.dir }
func (a *testAssets) ReadOnly() bool       { return false }
func (a *testAssets) Indexed() bool        { return a.indexed }
func (a *testAssets) Zone() *time.Location { return time.UTC }
func (a *testAssets) Selection() Rules     { return a.rules() }
func (a *testAssets) CutoffFor(days int) time.Time {
	return time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -days)
}
func (a *testAssets) ReadStop() (history.KBHistoryStop, bool) {
	var st history.KBHistoryStop
	ok, err := readJSONFile(filepath.Join(Dir(a.dir), "STOP"), &st)
	if err != nil {
		return history.KBHistoryStop{Code: "stop_file"}, true
	}
	return st, ok
}
func (a *testAssets) WriteStop(st history.KBHistoryStop) error {
	return writeJSONFile(filepath.Join(Dir(a.dir), "STOP"), st)
}
func (a *testAssets) RemoveStop() error {
	err := os.Remove(filepath.Join(Dir(a.dir), "STOP"))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
func (a *testAssets) HistoryState(id string) (history.HistoryState, bool, error) {
	var st history.HistoryState
	ok, err := readJSONFile(StatePathFor(a.dir, id), &st)
	return st, ok, err
}
func (a *testAssets) PutHistoryState(id string, st history.HistoryState) error {
	return writeJSONFile(StatePathFor(a.dir, id), st)
}

type testPlan struct {
	a         *testAssets
	appended  int
	Connector string
	Generated time.Time
	Approved  *time.Time
	List      []history.HistoryChat
	Reads     map[string]history.ReadPlan
}

func (a *testAssets) LoadPlan(source string) (Plan, bool, error) {
	p := &testPlan{a: a, Connector: source}
	ok, err := readJSONFile(p.path(), p)
	return p, ok, err
}
func (p *testPlan) path() string                         { return filepath.Join(Dir(p.a.dir), "plan-"+p.Connector+".json") }
func (p *testPlan) Source() string                       { return p.Connector }
func (p *testPlan) ChatCount() int                       { return len(p.List) }
func (p *testPlan) Chats() iter.Seq[history.HistoryChat] { return slices.Values(p.List) }
func (p *testPlan) GeneratedAt() time.Time               { return p.Generated }
func (p *testPlan) ApprovedAt() *time.Time               { return p.Approved }
func (p *testPlan) Regenerate(chats []history.HistoryChat, now time.Time) error {
	p.Generated = now
	before := len(p.List)
	for _, c := range ListedChats(chats) {
		if i := slices.IndexFunc(p.List, func(v history.HistoryChat) bool { return v.ID == c.ID }); i >= 0 {
			p.List[i] = c
		} else {
			p.List = append(p.List, c)
		}
	}
	p.appended += len(p.List) - before
	return nil
}
func (p *testPlan) save() error {
	if err := writeJSONFile(p.path(), p); err != nil {
		return err
	}
	p.appended = 0
	return nil
}
func (p *testPlan) RecordChats(chats []history.HistoryChat, now time.Time) error {
	if err := p.Regenerate(chats, now); err != nil {
		return err
	}
	return p.save()
}
func (p *testPlan) Approve(now time.Time) (Rules, error) {
	s := p.a.rules()
	if s.Stopgap() {
		return nil, history.ErrHistorySelectionUnavailable
	}
	p.Approved = &now
	p.Reads = map[string]history.ReadPlan{"": unlistedNeed(s, p.Connector)}
	for _, c := range p.List {
		if need := s.Need(p.Connector, c); need.Read {
			p.Reads[c.ID] = need
		}
	}
	return s, p.save()
}
func (p *testPlan) Check() (history.KBHistoryWidening, error) {
	return p.check(p.a.rules())
}
func (p *testPlan) check(s *testSelection) (history.KBHistoryWidening, error) {
	var w history.KBHistoryWidening
	if p.Approved == nil {
		return w, history.ErrHistoryNotApproved
	}
	if s.Stopgap() {
		return w, history.ErrHistorySelectionUnavailable
	}
	for _, c := range p.List {
		if s.Need(p.Connector, c).Wider(p.Reads[c.ID]) {
			w.Count++
		}
	}
	w.Unlisted = unlistedNeed(s, p.Connector).Wider(p.Reads[""])
	w.Changed = w.Unlisted || w.Count > 0
	return w, nil
}
func (p *testPlan) RevokeIfWidened() (int, error) {
	return p.review(p.a.rules(), false)
}
func (p *testPlan) Review(refresh bool) (int, error) {
	s := p.a.rules()
	if s.Stopgap() {
		return 0, history.ErrHistorySelectionUnavailable
	}
	candidate := *p
	scope := p.Reads[""]
	if refresh && p.Approved != nil && scope.Read && scope.Personal && !scope.Whole {
		candidate.Reads = maps.Clone(p.Reads)
		for _, c := range p.List[len(p.List)-p.appended:] {
			need := s.Need(p.Connector, c)
			if cmp.Or(c.Source, p.Connector) == p.Connector && s.Item(p.Connector, c.ID) == nil && need.Read && need.Personal && !need.Wider(scope) {
				candidate.Reads[c.ID] = need
			}
		}
	}
	n, err := candidate.review(s, refresh)
	if errors.Is(err, history.ErrHistoryNotApproved) {
		return 0, nil
	}
	if err == nil {
		*p = candidate
	}
	return n, err
}
func (p *testPlan) review(s *testSelection, refresh bool) (int, error) {
	w, err := p.check(s)
	if w.Changed {
		p.Approved, p.Reads = nil, nil
		if err := p.save(); err != nil {
			return 0, err
		}
		return max(1, w.Count), nil
	}
	if refresh && (err == nil || errors.Is(err, history.ErrHistoryNotApproved)) {
		return 0, p.save()
	}
	return 0, err
}
func (a *testAssets) Authorize(_ context.Context, r history.KBHistoryRead) (time.Time, error) {
	p, ok, err := a.LoadPlan(r.Source)
	if err != nil || !ok {
		return time.Time{}, history.ErrHistoryNotApproved
	}
	w, err := p.Check()
	c := chatOf(p, r.Chat.ID)
	old := a.chats[archiveID(r.Chat.Source, r.Chat.ID)]
	if err != nil || w.Changed || c == nil || c.FiledAs != r.Chat.Source || c.Kind != r.Chat.Kind || old != nil && old.SourceID != r.Chat.ID {
		return time.Time{}, history.ErrHistoryNotApproved
	}
	need := a.rules().Need(r.Source, r.Chat)
	if !need.Read {
		return time.Time{}, history.ErrHistoryNotApproved
	}
	if need != r.Need {
		return time.Time{}, history.ErrHistoryReadChanged
	}
	return p.GeneratedAt(), nil
}

type testLine struct {
	at         time.Time
	text, rule string
}
type testChat struct {
	ID, Source, SourceID, Kind, HistoryMode string
	Messages                                int
	Mine                                    bool
	lines                                   map[string]testLine
}

func (a *testAssets) HasArchive(id string) bool        { return a.chats[id] != nil }
func (a *testAssets) Chat(id string) (*testChat, bool) { c, ok := a.chats[id]; return c, ok }
func (a *testAssets) PutChat(c *testChat) error        { a.chats[c.ID] = c; return nil }
func (a *testAssets) text(id string) string {
	c := a.chats[id]
	if c == nil {
		return ""
	}
	lines := slices.Collect(maps.Values(c.lines))
	slices.SortFunc(lines, func(x, y testLine) int {
		if n := x.at.Compare(y.at); n != 0 {
			return n
		}
		return strings.Compare(x.text, y.text)
	})
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line.text)
		b.WriteByte('\n')
	}
	return b.String()
}

// Capture the submitted messages and context classifications. Delay
// publication until all the simulated downloads have completed.
func (a *testAssets) WriteHistory(ctx context.Context, r history.KBHistoryRead, msgs []history.SourceMessage, opt history.KBHistoryWindow) (int, error) {
	if a.writeError != nil {
		if err := a.writeError(ctx); err != nil {
			return 0, err
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	id := archiveID(r.Chat.Source, r.Chat.ID)
	c := a.chats[id]
	if c == nil {
		c = &testChat{ID: id, SourceID: r.Chat.ID, HistoryMode: historyMode(r.Need), lines: map[string]testLine{}}
	}
	s := a.rules()
	rules := s.Anchors(r.Source, r.Chat.Source)
	batch := map[string]testLine{}
	for _, m := range msgs {
		key := historyKey(m)
		if m.Type == history.TypeOmitted {
			key = m.At.String() + m.Text
		}
		rule := r.Chat.Kind
		switch {
		case m.Type == history.TypeOmitted:
			rule = "omitted"
		case m.Mine || opt.NearMine != nil && opt.NearMine(m):
			rule = "mine"
		case rules.Mention(m) || opt.NearMention != nil && opt.NearMention(m):
			rule = "mentions"
		}
		if days := s.rule(r.Source, r.Chat.Source, rule).Days; days != nil && m.At.Before(a.CutoffFor(*days)) {
			continue
		}
		if _, ok := c.lines[key]; ok {
			continue
		}
		if _, ok := batch[key]; ok {
			continue
		}
		var b strings.Builder
		c.Mine = c.Mine || m.Mine
		b.WriteString(m.Text)
		for _, media := range m.Media {
			if m.Type == "FILE" {
				b.WriteString("[file]")
				continue
			}
			if opt.Download == nil || m.At.Before(a.CutoffFor(cmp.Or(a.AttachmentDaysBySource[r.Chat.Source], 30))) {
				continue
			}
			image, err := opt.Download(ctx, media)
			if errors.Is(err, history.ErrDownloadAborted) {
				return 0, err
			}
			b.WriteString("[image]")
			if err == nil && history.HistoryImageAllowed(image) {
				b.WriteString("(fetched:" + media + ")")
			}
		}
		batch[key] = testLine{m.At, b.String(), rule}
	}
	if len(batch) == 0 {
		return 0, nil
	}
	maps.Copy(c.lines, batch)
	a.chats[id] = c
	c.Messages = len(c.lines)
	return len(batch), nil
}

// StatePathFor is a chat's state file, for tests that look at it.
func StatePathFor(data, chatID string) string {
	return filepath.Join(Dir(data), "state", textfmt.SafeID(chatID)+".json")
}
