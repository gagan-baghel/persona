package memorydream

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

func preferenceMessage(item proto.Item) (string, bool) { return item.Text, item.Kind == proto.KindText }

func preferenceMessages(items []proto.Item, after int) ([]string, int) {
	messages, _, seq := Messages(items, after, preferenceMessage)
	return messages, seq
}

func TestMemoryDreamDefersMessagesWithoutSkippingTheirSequence(t *testing.T) {
	first := strings.Repeat("a", 2800)
	waiting := strings.Repeat("b", 1000)
	var items []proto.Item
	for seq := 1; seq <= 4; seq++ {
		items = append(items, proto.Item{Seq: seq, Role: "user", Kind: proto.KindText, Text: first})
	}
	items = append(items,
		proto.Item{Seq: 5, Role: "user", Kind: proto.KindText, Text: waiting},
		proto.Item{Seq: 6, Role: "user", Kind: proto.KindText, Text: "later but shorter"},
	)
	batch, seq := preferenceMessages(items, 0)
	if len(batch) != 4 || seq != 4 {
		t.Fatalf("first pass: %d messages, checkpoint %d", len(batch), seq)
	}
	batch, seq = preferenceMessages(items, seq)
	if !reflect.DeepEqual(batch, []string{waiting, "later but shorter"}) || seq != 6 {
		t.Fatalf("second pass: %d messages, checkpoint %d", len(batch), seq)
	}
}

func TestMemoryDreamIncludesExcerptOfAnOversizedMessage(t *testing.T) {
	prefix := strings.Repeat("a", 3000-len("\n[Message truncated]")-1)
	items := []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: prefix + "\u754c followed by more words that do not fit in this excerpt"},
		{Seq: 2, Role: "user", Kind: proto.KindText, Text: "next"},
	}
	batch, seq := preferenceMessages(items, 0)
	if !reflect.DeepEqual(batch, []string{prefix + "\n[Message truncated]", "next"}) || seq != 2 {
		t.Fatalf("unexpected batch of %d messages at checkpoint %d", len(batch), seq)
	}
}

func TestMemoryDreamIncludesEveryTextBlockFromOneLine(t *testing.T) {
	line := []byte(`{"type":"user","uuid":"one-user-line","message":{"role":"user","content":[{"type":"text","text":"I always prefer tea."},{"type":"text","text":"Always answer in English."}]}}`)
	items := transcript.ParseLine(7, line, &transcript.Meta{})
	if len(items) != 2 || items[0].Seq != 7 || items[1].Seq != 7 {
		t.Fatalf("parser did not produce two same-line text items: %+v", items)
	}
	messages, seq := preferenceMessages(items, 0)
	want := []string{"I always prefer tea.", "Always answer in English."}
	if !reflect.DeepEqual(messages, want) || seq != 7 {
		t.Fatalf("messages = %q, checkpoint = %d; want %q, 7", messages, seq, want)
	}
	if messages, seq := preferenceMessages(items, 8); len(messages) != 0 || seq != 8 {
		t.Fatalf("an earlier checkpoint moved backward: messages=%q checkpoint=%d", messages, seq)
	}
}

func TestMemoryDreamKeepsSameSequenceGroupTogether(t *testing.T) {
	want := make([]string, 5)
	items := make([]proto.Item, len(want))
	for i := range want {
		want[i] = strings.Repeat(string(rune('a'+i)), 2800)
		items[i] = proto.Item{Seq: 7, Role: "user", Kind: proto.KindText, Text: want[i]}
	}
	next := []byte(`{"type":"user","uuid":"next-user-line","message":{"role":"user","content":[{"type":"text","text":"later"}]}}`)
	items = append(items, transcript.ParseLine(8, next, &transcript.Meta{})...)

	batch, seq := preferenceMessages(items, 0)
	if !reflect.DeepEqual(batch, want) || seq != 7 {
		t.Fatalf("first pass: %d messages, checkpoint %d; want all five sequence-7 messages, checkpoint 7", len(batch), seq)
	}
	var bytes int
	for _, message := range batch {
		bytes += len(message)
	}
	if bytes != 14000 {
		t.Fatalf("first pass contains %d bytes, want 14000", bytes)
	}
	batch, seq = preferenceMessages(items, seq)
	if !reflect.DeepEqual(batch, []string{"later"}) || seq != 8 {
		t.Fatalf("second pass: messages = %q, checkpoint %d; want later, 8", batch, seq)
	}
	batch, seq = preferenceMessages(items, seq)
	if len(batch) != 0 || seq != 8 {
		t.Fatalf("third pass: messages = %q, checkpoint %d; want empty, 8", batch, seq)
	}
}

type preferencesTestStore map[string][]byte

func (s preferencesTestStore) Setting(_ context.Context, key string, value any) (bool, error) {
	data, ok := s[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal(data, value)
}

func (s preferencesTestStore) PutSetting(_ context.Context, key string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	s[key] = data
	return nil
}

type preferencesTestHost struct {
	page                     Page
	reads, generated, writes int
}

func (h *preferencesTestHost) Recent(context.Context, string, string) (Page, error) {
	return h.page, nil
}

func (h *preferencesTestHost) Memory(context.Context, string, string) (Snapshot, error) {
	h.reads++
	return Snapshot{Transactional: true, Revision: "initial"}, nil
}

func (h *preferencesTestHost) Generate(context.Context, string) (string, error) {
	h.generated++
	return "", nil
}

func (*preferencesTestHost) CanWrite(context.Context, string, string) bool { return true }

func (h *preferencesTestHost) Apply(context.Context, Run, Change, bool) (WriteState, error) {
	h.writes++
	return Applied, nil
}

func (*preferencesTestHost) Message(item proto.Item) (string, bool) { return preferenceMessage(item) }
func (*preferencesTestHost) Nonce() string                          { return "fixed" }
func (*preferencesTestHost) Log(string, ...any)                     {}

func readPreferenceProgress(t *testing.T, store preferencesTestStore) Progress {
	t.Helper()
	var progress Progress
	if ok, err := store.Setting(t.Context(), ProgressKey, &progress); err != nil || !ok {
		t.Fatalf("read preference checkpoint: found=%v, err=%v", ok, err)
	}
	return progress
}

func TestMemoryDreamRecordsNoNewInputWithoutMovingCheckpoint(t *testing.T) {
	store := make(preferencesTestStore)
	before := Progress{Machine: "server", Session: "main", Seq: 10, History: "transcript",
		CheckedAt: time.Now().UTC().Add(-25 * time.Hour)}
	if err := store.PutSetting(t.Context(), ProgressKey, before); err != nil {
		t.Fatal(err)
	}
	h := &preferencesTestHost{page: Page{History: before.History, Items: []proto.Item{
		{Seq: 10, Role: "user", Kind: proto.KindText, Text: "Already processed"},
		{Seq: 11, Role: "assistant", Kind: proto.KindText, Text: "A reply"},
		{Seq: 12, Role: "user", Kind: proto.KindText, Text: "An automated wake", Wake: true},
	}}}
	p := PreferencesOn(store, h)
	p.Run(t.Context(), "server", "main", "/home/example", "default")
	p.Run(t.Context(), "server", "main", "/home/example", "default")
	if got := readPreferenceProgress(t, store); h.reads != 0 || h.generated != 0 || h.writes != 0 || got != before {
		t.Fatalf("quiet pass: memory reads=%d, model calls=%d, writes=%d, checkpoint=%+v", h.reads, h.generated, h.writes, got)
	}
	h.page.Items = append(h.page.Items, proto.Item{Seq: 13, Role: "user", Kind: proto.KindText, Text: "A new preference"})
	p.Run(t.Context(), "server", "main", "/home/example", "default")
	if got := readPreferenceProgress(t, store); h.reads != 1 || h.generated != 1 || got.Seq != 13 {
		t.Fatalf("new input: memory reads=%d, model calls=%d, checkpoint=%+v", h.reads, h.generated, got)
	}
}

func TestMemoryDreamTracksTranscriptHistory(t *testing.T) {
	for _, tc := range []struct {
		name, answer, wantHistory string
		seq, wantSeq              int
		wantModel                 bool
	}{
		{"changed transcript", "replacement", "replacement", 2, 2, true},
		{"older node omits history", "", "original", 101, 101, true},
		{"same transcript", "original", "original", 2, 100, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := make(preferencesTestStore)
			before := Progress{Machine: "server", Session: "main", Seq: 100, History: "original", CheckedAt: time.Now().Add(-48 * time.Hour)}
			if err := store.PutSetting(t.Context(), ProgressKey, before); err != nil {
				t.Fatal(err)
			}
			h := &preferencesTestHost{page: Page{History: tc.answer, Items: []proto.Item{
				{Seq: tc.seq, Role: "user", Kind: proto.KindText, Text: "I prefer tea."},
			}}}
			PreferencesOn(store, h).Run(t.Context(), "server", "main", "/home/example", "default")
			got := readPreferenceProgress(t, store)
			if got.Seq != tc.wantSeq || got.History != tc.wantHistory {
				t.Fatalf("checkpoint = %+v", got)
			}
			if called := h.generated != 0; called != tc.wantModel {
				t.Fatalf("model called = %v, want %v", called, tc.wantModel)
			}
		})
	}
}
