package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/kb"
)

type kbSentFailure struct{ *kbStore }

func (*kbSentFailure) SentAsUsersForArchive(context.Context, string, time.Time, time.Time) ([]db.SentAsUser, error) {
	return nil, errors.New("ledger unavailable")
}

func TestKBDaySentDatabaseAndTimezone(t *testing.T) {
	database, err := db.Open(context.Background(), newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	s := kbServiceOn(t, rootDayHub(), database, t.TempDir(), nil)
	e := kbEng(t, s)
	zone, err := time.LoadLocation("Etc/GMT-8")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.Rezone(zone); err != nil {
		t.Fatal(err)
	}
	chat := &kb.Chat{ID: "example-sent-thread", Source: "example", SourceID: "thread", Name: "Example"}
	if err := e.Store.PutChat(chat); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 3, 0, 0, 0, 0, zone)
	// i18n-ignore: the archive's canonical owner label
	owner := "我"
	if err := e.Store.AppendMessages(chat, []kb.Line{
		{At: at, Sender: owner, Text: "unique\n  content"},
		{At: at.Add(10 * time.Minute), Sender: owner, Text: "unique content"},
		{At: at.Add(-time.Minute), Sender: owner, Text: "boundary duplicate"},
		{At: at, Sender: owner, Text: "boundary duplicate"},
		{At: at, Sender: "Example", Text: "someone else"},
	}); err != nil {
		t.Fatal(err)
	}
	id, err := database.RecordSentAsUser(context.Background(), db.SentAsUser{At: at.Add(-15 * time.Second), Connector: "example", Target: json.RawMessage(`{"chat":"thread"}`), Text: "unique content"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.MarkSentAsUserRecalled(context.Background(), id, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"boundary duplicate", "someone else"} {
		if _, err := database.RecordSentAsUser(context.Background(), db.SentAsUser{At: at.Add(-15 * time.Second), Connector: "example", Target: json.RawMessage(`{"chat":"thread"}`), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	for _, day := range []string{"2026-01-02", "2026-01-03"} {
		params, _ := json.Marshal(assistantwire.KBDayParams{ID: assistantwire.KBEntityID(chat.ID), Day: day})
		out, ok, err := s.Request(context.Background(), assistantwire.MethodKBExtensionDay, params)
		if err != nil || !ok {
			t.Fatalf("RPC: %v %v", ok, err)
		}
		got := out.(assistantwire.KBDayResult)
		if got.SentOrigin != "available" {
			t.Fatal(got)
		}
		for i, m := range got.Messages {
			want := day == "2026-01-03" && i == 0
			if (m.SentBy == "assistant") != want || (want && (m.SentLedgerID != id || m.RecalledAt == nil)) {
				t.Fatalf("%s row %d: %+v", day, i, m)
			}
		}
	}
	// Direct, ordinary kb.day never leaks privileged markers.
	out, _, err := s.Request(context.Background(), assistantwire.MethodKBDay, json.RawMessage(`{"id":"example-sent-thread","day":"2026-01-03"}`))
	if err != nil {
		t.Fatal(err)
	}
	plain := out.(assistantwire.KBDayResult)
	if plain.SentOrigin != "unavailable" || plain.Messages[0].SentBy != "" {
		t.Fatal(plain)
	}
}

func TestKBDaySentStoreFailure(t *testing.T) {
	for _, store := range []platform.Store{newKBStore(), &kbSentFailure{newKBStore()}} {
		s := kbServiceOn(t, rootDayHub(), store, t.TempDir(), nil)
		e := kbEng(t, s)
		chat := &kb.Chat{ID: "example-thread", Source: "example", SourceID: "thread"}
		if err := e.Store.PutChat(chat); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-time.Hour)
		if err := e.Store.AppendMessages(chat, []kb.Line{{At: at, Sender: "Example", Text: "content"}}); err != nil {
			t.Fatal(err)
		}
		got, err := s.host.DaySent(context.Background(), e, assistantwire.KBDayParams{ID: assistantwire.KBEntityID(chat.ID), Day: at.In(e.Store.Zone()).Format("2006-01-02")})
		_, failure := store.(*kbSentFailure)
		if failure && err == nil || !failure && (err != nil || got.SentOrigin != "unavailable") {
			t.Fatalf("got=%+v err=%v", got, err)
		}
	}
}

// kbSentLedgerStore is a store with a sent-as-user ledger: the rows it was given, by connector and time.
type kbSentLedgerStore struct {
	*kbStore
	rows   []db.SentAsUser
	fail   bool   // the ledger does not answer
	onRead func() // runs as the ledger is read
}

func (st *kbSentLedgerStore) SentAsUsersForArchive(_ context.Context, connector string, since, until time.Time) ([]db.SentAsUser, error) {
	if st.onRead != nil {
		st.onRead()
	}
	if st.fail {
		return nil, errors.New("ledger unavailable")
	}
	var out []db.SentAsUser
	for _, row := range st.rows {
		if row.Connector == connector && !row.At.Before(since) && row.At.Before(until) {
			out = append(out, row)
		}
	}
	return out, nil
}

// sentLedgerDay archives two lines of yesterday in a chat of the connector "example", the first sent from Persona
// (st's ledger has it), and gives the day as an extension with sent.read reads it (kb.extension_day).
func sentLedgerDay(t *testing.T, s *Component, st *kbSentLedgerStore) assistantwire.KBDayResult {
	t.Helper()
	e := kbEng(t, s)
	chat := &kb.Chat{ID: "example-thread", Source: "example", SourceID: "thread", Name: "Example"}
	if err := e.Store.PutChat(chat); err != nil {
		t.Fatal(err)
	}
	y := time.Now().In(e.Store.Zone()).AddDate(0, 0, -1)
	at := time.Date(y.Year(), y.Month(), y.Day(), 12, 0, 0, 0, e.Store.Zone())
	// i18n-ignore: the archive's canonical owner label
	owner := "我"
	if err := e.Store.AppendMessages(chat, []kb.Line{{At: at, Sender: owner, Text: "sent from Persona"}, {At: at.Add(time.Minute), Sender: owner, Text: "typed by hand"}}); err != nil {
		t.Fatal(err)
	}
	st.rows = []db.SentAsUser{{ID: 7, At: at.Add(10 * time.Second), Connector: "example", Target: json.RawMessage(`{"chat":"thread"}`), Text: "sent from Persona"}}
	params, _ := json.Marshal(assistantwire.KBDayParams{ID: assistantwire.KBEntityID(chat.ID), Day: at.Format("2006-01-02")})
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBExtensionDay, params)
	if err != nil || !ok {
		t.Fatalf("kb.extension_day: %v %v", ok, err)
	}
	return out.(assistantwire.KBDayResult)
}

// The marks are the core's: a manager without the knowledge-history module (c.ui nil, as persona_core_only and a switched-
// off module have it) marks the lines its ledger has, and an ordinary kb.day never shows them.
func TestKBDaySentWithoutTheModule(t *testing.T) {
	st := &kbSentLedgerStore{kbStore: newKBStore()}
	s := kbServiceOn(t, rootDayHub(), st, t.TempDir(), nil)
	s.ui = nil
	day := sentLedgerDay(t, s, st)
	if day.SentOrigin != "available" || len(day.Messages) != 2 || day.Messages[0].SentBy != "assistant" || day.Messages[0].SentLedgerID != 7 || day.Messages[1].SentBy != "" {
		t.Fatalf("marked day: %+v", day)
	}
	out, _, err := s.Request(context.Background(), assistantwire.MethodKBDay, json.RawMessage(`{"id":"example-thread","day":"`+day.Day+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if plain := out.(assistantwire.KBDayResult); plain.SentOrigin != "unavailable" || plain.Messages[0].SentBy != "" {
		t.Fatalf("plain kb.day: %+v", plain)
	}
}

type kbSentSource struct{}

func (kbSentSource) Name() string                                        { return "example" }
func (kbSentSource) Chats(context.Context, int) ([]kb.SourceChat, error) { return nil, nil }
func (kbSentSource) Messages(context.Context, kb.SourceChat, string, int) ([]kb.SourceMessage, string, bool, error) {
	return nil, "", false, nil
}
func (kbSentSource) Download(context.Context, string, string) error { return nil }

func TestKBDaySentIngestedReference(t *testing.T) {
	database, err := db.Open(context.Background(), newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(database.Close)
	s := kbServiceOn(t, rootDayHub(), database, t.TempDir(), nil)
	e := kbEng(t, s)
	recent := time.Now().In(e.Store.Zone()).AddDate(0, 0, -1)
	at := time.Date(recent.Year(), recent.Month(), recent.Day(), 12, 0, 0, 0, e.Store.Zone())
	n, err := e.Ingest(context.Background(), kbSentSource{}, kb.SourceChat{ID: "thread", Name: "Example", Kind: "group"}, []kb.SourceMessage{
		{ID: "assistant-ref", At: at, Text: "archived rendering", Mine: true},
		{ID: "human-ref", At: at.Add(time.Minute), Text: "ledger words", Mine: true},
	})
	if err != nil || n != 2 {
		t.Fatalf("ingest %d: %v", n, err)
	}
	id, err := database.RecordSentAsUser(context.Background(), db.SentAsUser{At: at, Connector: "example", Target: json.RawMessage(`{"chat":"thread"}`), Text: "ledger words", MessageRef: "assistant-ref"})
	if err != nil {
		t.Fatal(err)
	}
	params, _ := json.Marshal(assistantwire.KBDayParams{ID: "example-thread", Day: at.In(e.Store.Zone()).Format("2006-01-02")})
	out, ok, err := s.Request(context.Background(), assistantwire.MethodKBExtensionDay, params)
	if err != nil || !ok {
		t.Fatalf("RPC handled=%v error=%v", ok, err)
	}
	got := out.(assistantwire.KBDayResult)
	if len(got.Messages) != 2 || got.Messages[0].SentLedgerID != id || got.Messages[1].SentBy != "" {
		t.Fatalf("ref matching: %+v", got)
	}
}
