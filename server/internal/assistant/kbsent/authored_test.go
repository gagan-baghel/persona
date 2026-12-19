package kbsent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

// Only a row a model wrote marks its line, with who wrote it and its tone card (#28305). A row of the owner's own
// typing, written with authored or (before the column) told by its let_through, and a bot's send leave the line
// unmarked, yet still take part: the same text from one of them and a model's row near it is ambiguous.
func TestKBMarkSentOnlyTheModelsRows(t *testing.T) {
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	chat := &kb.Chat{Source: "example", SourceID: "thread"}
	row := func(id int64, text string, authored proto.SentAuthored, through string) connectorwire.SentAsUser {
		return connectorwire.SentAsUser{ID: id, At: at.Add(20 * time.Second), Connector: "example", Target: json.RawMessage(`{"chat":"thread"}`),
			Text: text, Authored: authored, LetThrough: json.RawMessage(through)}
	}
	edited := row(1, "edited", proto.SentAuthoredModelEdited, `{"kind":"card"}`)
	edited.ToneCard = "warm-brief"
	for _, tc := range []struct {
		name     string
		rows     []connectorwire.SentAsUser
		want     int64
		authored proto.SentAuthored
		card     proto.ToneCardID
	}{
		{"a model's row", []connectorwire.SentAsUser{row(1, "edited", proto.SentAuthoredModel, `{"kind":"rule"}`)}, 1, proto.SentAuthoredModel, ""},
		{"an edited one with its tone card", []connectorwire.SentAsUser{edited}, 1, proto.SentAuthoredModelEdited, "warm-brief"},
		{"a row before the column, a card edited", []connectorwire.SentAsUser{row(1, "edited", "", `{"kind":"card","edited_from":"draft"}`)}, 1, proto.SentAuthoredModelEdited, ""},
		{"the owner's composer", []connectorwire.SentAsUser{row(1, "edited", proto.SentAuthoredOwner, `{"kind":"user_direct","surface":"composer"}`)}, 0, "", ""},
		{"the composer before the column", []connectorwire.SentAsUser{row(1, "edited", "", `{"kind":"user_direct","surface":"composer"}`)}, 0, "", ""},
		{"the Inbox reply box before the column", []connectorwire.SentAsUser{row(1, "edited", "", `{"kind":"user_direct","surface":"inbox_reply"}`)}, 0, "", ""},
		{"a newer peer's authorship", []connectorwire.SentAsUser{row(1, "edited", "someone_new", `{"kind":"rule"}`)}, 0, "", ""},
		{"the owner's row makes a model's ambiguous", []connectorwire.SentAsUser{row(1, "edited", proto.SentAuthoredModel, `{}`),
			row(2, "edited", proto.SentAuthoredOwner, `{"kind":"user_direct","surface":"composer"}`)}, 0, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := kb.DayMessage{}
			kbMarkSent([]kbSentLine{{message: &m, mine: true, minute: at, body: "edited"}}, chat, tc.rows)
			if m.SentLedgerID != tc.want || m.Authored != tc.authored || m.ToneCard != tc.card || (tc.want != 0) != (m.SentBy == "assistant") {
				t.Fatalf("marked %+v", m)
			}
		})
	}
	bot := connectorwire.SentAsUser{ID: 5, At: at, Connector: "larkcli", Target: json.RawMessage(`{"chat":"oc_grp","identity":"bot"}`), Text: "hi",
		Authored: proto.SentAuthoredModel}
	m := kb.DayMessage{}
	kbMarkSent([]kbSentLine{{message: &m, mine: true, minute: at, body: "hi"}}, &kb.Chat{Connector: "larksync", Source: "larksync", SourceID: "oc_grp"},
		[]connectorwire.SentAsUser{bot})
	if m.SentBy != "" {
		t.Fatalf("a bot's send marked the owner's line: %+v", m)
	}
}

// A Lark chat's sends are matched under every Lark connector id: a lark-cli send by its open-platform chat, a gateway
// chat's by its paired chat's id (the crosswalk), never another source's chat. A gateway line's id and an
// open-platform row's do not keep the text from matching; two ids of one space that differ do.
func TestKBMarkSentAcrossLarkConnectors(t *testing.T) {
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	cli := connectorwire.SentAsUser{ID: 7, At: at.Add(10 * time.Second), Connector: "larkcli", Action: "message_send",
		Target: json.RawMessage(`{"chat":"oc_grp","identity":"user","thread":"larkcli:chat:oc_grp"}`), Text: "See you at four.", MessageRef: "om_1",
		Authored: proto.SentAuthoredModel}
	node := connectorwire.SentAsUser{ID: 8, At: at.Add(10 * time.Second), Connector: "lark", Action: "POST /conversations/feed_grp/messages",
		Target: json.RawMessage(`{"conversation":"feed_grp"}`), Text: "See you at four."}
	for _, tc := range []struct {
		name  string
		chat  *kb.Chat
		peers []string
		ref   string
		row   connectorwire.SentAsUser
		want  int64
	}{
		{"the sync archive by the open-platform id", &kb.Chat{Connector: "larksync", Source: "larksync", SourceID: "oc_grp"}, nil, "", cli, 7},
		{"the sync archive by the message id alone", &kb.Chat{Connector: "larksync", Source: "larksync", SourceID: "oc_other"}, nil, "om_1", cli, 7},
		{"the gateway archive through its pair", &kb.Chat{Connector: "lark", Source: "lark", SourceID: "feed_grp"}, []string{"oc_grp"}, "g_1", cli, 7},
		{"the gateway archive without a pair", &kb.Chat{Connector: "lark", Source: "lark", SourceID: "feed_grp"}, nil, "g_1", cli, 0},
		{"the sync archive by the gateway's row through its pair", &kb.Chat{Connector: "larksync", Source: "larksync", SourceID: "oc_grp"}, []string{"feed_grp"}, "om_9", node, 8},
		{"another id of the same space", &kb.Chat{Connector: "larksync", Source: "larksync", SourceID: "oc_grp"}, nil, "om_2", cli, 0},
		{"a chat of another source", &kb.Chat{Connector: "example", Source: "example", SourceID: "oc_grp"}, []string{"oc_grp"}, "", cli, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := kb.DayMessage{}
			newKBSentChat(tc.chat, tc.peers).mark([]kbSentLine{{message: &m, mine: true, minute: at, body: kbSentText("See you at four."),
				identity: kb.MessageIdentity{Ref: tc.ref, Mine: true}}}, []connectorwire.SentAsUser{tc.row})
			if m.SentLedgerID != tc.want {
				t.Fatalf("marked %+v, want ledger %d", m, tc.want)
			}
		})
	}
}

type kbSentSource struct{ name string }

func (s kbSentSource) Name() string                                      { return s.name }
func (kbSentSource) Chats(context.Context, int) ([]kb.SourceChat, error) { return nil, nil }
func (kbSentSource) Messages(context.Context, kb.SourceChat, string, int) ([]kb.SourceMessage, string, bool, error) {
	return nil, "", false, nil
}
func (kbSentSource) Download(context.Context, string, string) error { return nil }

// kbSentLedger is the ledger by connector, as SentAsUsersForArchive reads it.
type kbSentLedger struct {
	rows  []connectorwire.SentAsUser
	asked []string
}

func (l *kbSentLedger) SentAsUsersForArchive(_ context.Context, connector string, since, until time.Time) ([]connectorwire.SentAsUser, error) {
	l.asked = append(l.asked, connector)
	var out []connectorwire.SentAsUser
	for _, r := range l.rows {
		if r.Connector == connector && !r.At.Before(since) && r.At.Before(until) {
			out = append(out, r)
		}
	}
	return out, nil
}

// A gateway chat's day reads every Lark connector's rows and its crosswalk pair: a lark-cli send of a model's draft is
// marked with who wrote it, the owner's composer line beside it is not; without the pair nothing names the chat. A
// crosswalk that cannot be read fails the day rather than reading as fewer marks.
func TestDayMarksALarkChatThroughItsPair(t *testing.T) {
	st, err := kb.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &kb.Engine{Store: st, Owner: "我", Logf: func(string, ...any) {}} // i18n-ignore: the archive's canonical owner label
	ctx := context.Background()
	at := time.Now().In(st.Zone()).Add(-2 * time.Hour).Truncate(time.Minute)
	if _, err := e.Ingest(ctx, kbSentSource{name: "lark"}, kb.SourceChat{ID: "feed_grp", Name: "Team", Kind: "group"}, []kb.SourceMessage{
		{ID: "g1", At: at, Text: "See you at four.", Mine: true},
		{ID: "g2", At: at.Add(time.Minute), Text: "Typed by hand.", Mine: true},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Ingest(ctx, kbSentSource{name: "larksync"}, kb.SourceChat{ID: "oc_grp", Name: "Team", Kind: "group"}, []kb.SourceMessage{
		{ID: "om_0", At: at.Add(-48 * time.Hour), Text: "An older line.", SenderName: "Example A"},
	}); err != nil {
		t.Fatal(err)
	}
	ledger := &kbSentLedger{rows: []connectorwire.SentAsUser{
		{ID: 1, At: at.Add(15 * time.Second), Connector: "larkcli", Action: "message_send", Target: json.RawMessage(`{"chat":"oc_grp","identity":"user"}`),
			Text: "See you at four.", MessageRef: "om_1", Authored: proto.SentAuthoredModelEdited, ToneCard: "warm-brief", ToneCardVersion: 7},
		{ID: 2, At: at.Add(time.Minute + 15*time.Second), Connector: "larkcli", Action: "message_send", Target: json.RawMessage(`{"chat":"oc_grp","identity":"user"}`),
			Text: "Typed by hand.", MessageRef: "om_2", Authored: proto.SentAuthoredOwner},
	}}
	params := assistantwire.KBDayParams{ID: assistantwire.KBEntityID(kb.ChatID("lark", "feed_grp")), Day: at.Format("2006-01-02")}
	walk := filepath.Join(st.Dir, kb.KindChat, ".crosswalk.json")
	day := func() (map[string]kb.DayMessage, error) {
		ledger.asked = nil
		out, err := Day(ctx, ledger, nil, e, params)
		if err != nil {
			return nil, err
		}
		if out.SentOrigin != "available" {
			t.Fatalf("sent origin %q", out.SentOrigin)
		}
		byText := map[string]kb.DayMessage{}
		for _, m := range out.Messages {
			byText[m.Text[6:]] = m
		}
		return byText, nil
	}
	got, err := day()
	if err != nil {
		t.Fatal(err)
	}
	if m := got["我: See you at four."]; m.SentBy != "" || len(ledger.asked) != 3 { // i18n-ignore: archive owner data
		t.Fatalf("without the pair: %+v, asked %v", got, ledger.asked)
	}
	if err := os.WriteFile(walk, []byte(`{"larksync-oc_grp":"lark-feed_grp"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err = day(); err != nil {
		t.Fatal(err)
	}
	if m := got["我: See you at four."]; m.SentBy != "assistant" || m.SentLedgerID != 1 || m.Authored != proto.SentAuthoredModelEdited || m.ToneCard != "warm-brief" || m.ToneCardVersion != 7 { // i18n-ignore: archive owner data
		t.Fatalf("the model's line: %+v", got)
	}
	if m := got["我: Typed by hand."]; m.SentBy != "" || m.SentLedgerID != 0 || m.Authored != "" { // i18n-ignore: archive owner data
		t.Fatalf("the owner's line: %+v", got)
	}
	if err := os.WriteFile(walk, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := day(); err == nil {
		t.Fatal("a crosswalk that cannot be read read as no pair")
	}
}
