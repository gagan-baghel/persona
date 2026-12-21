package knowledge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/kbwire"
)

func historyImport(t *testing.T) (*kbCheckpointHarness, assistantwire.KBHistoryAssets, assistantwire.KBHistoryRead) {
	t.Helper()
	h := newKBCheckpointHarness(t)
	h.s.ui = toolUI{}
	chat := connectorwire.HistoryChat{ID: "thread", Kind: "dm", Name: "Example"}
	h.writeApprovedPlan([]connectorwire.HistoryChat{chat}, time.Now().UTC())
	a, err := (knowledgeUIHost{h.s}).HistoryAssets(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	r := assistantwire.KBHistoryRead{Source: "example", Chat: chat, Need: a.Selection().Need("example", chat)}
	return h, a, r
}

func TestHistoryAssetCommitRechecksApproval(t *testing.T) {
	for _, change := range []string{"chat", "filing", "days", "source", "disabled", "readonly", "replaced", "withdrawn", "during download"} {
		t.Run(change, func(t *testing.T) {
			h, a, r := historyImport(t)
			ctx := t.Context()
			if _, err := a.Authorize(ctx, r); err != nil {
				t.Fatal(err)
			}
			msg := kbwire.SourceMessage{ID: "one", Type: "TEXT", Text: "private", At: time.Now()}
			var window assistantwire.KBHistoryWindow
			withdraw := func() {
				p := kb.NewHistoryPlan("example")
				if err := p.RecordChats(h.data, []connectorwire.HistoryChat{r.Chat}, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			switch change {
			case "chat":
				r.Chat.ID = "elsewhere"
			case "filing":
				r.Chat.Source = "other"
			case "days":
				r.Need.Days++
			case "source":
				h.f.hello.KB.History.Sources = nil
			case "disabled":
				h.s.ui = nil
			case "readonly":
				h.f.hello.KB.ReadOnly = true
			case "replaced":
				h.writeApprovedPlan([]connectorwire.HistoryChat{{ID: "thread", Kind: "group"}}, time.Now())
			case "withdrawn":
				withdraw()
			case "during download":
				msg.Type = "IMAGE"
				msg.Media = []string{"photo"}
				called := false
				window.Download = func(context.Context, string) (connectorwire.Media, error) {
					called = true
					withdraw()
					return connectorwire.Media{Mime: "image/png", Data: []byte("image")}, nil
				}
				defer func() {
					if !called {
						t.Error("missing media request")
					}
				}()
			}
			n, err := a.WriteHistory(ctx, r, []kbwire.SourceMessage{msg}, window)
			want := kbwire.ErrHistoryNotApproved
			if change == "days" {
				want = kbwire.ErrHistoryReadChanged
			}
			if n != 0 || !errors.Is(err, want) {
				t.Fatalf("write = %d, %v", n, err)
			}
			if _, ok := h.e.Store.Chat("example-thread"); ok {
				t.Fatal("unapproved page was committed")
			}
		})
	}
}

func TestHistoryAssetsSurviveModuleOff(t *testing.T) {
	h, a, r := historyImport(t)
	ctx := t.Context()
	now := time.Now().In(a.Zone()).Add(-time.Hour)
	id := "example-thread"
	messages := []kbwire.SourceMessage{{At: now, ID: "1", Text: "kept", Mine: true}, {At: a.CutoffFor(r.Need.Days).Add(-time.Hour), ID: "2", Text: "expired"}}
	for _, want := range []int{1, 0} {
		if n, err := a.WriteHistory(ctx, r, messages, assistantwire.KBHistoryWindow{}); err != nil || n != want {
			t.Fatalf("write %d, %v", n, err)
		}
	}
	st := kbwire.HistoryState{Source: "example", Connector: "example", SourceID: "thread", State: kbwire.HistoryRunning, Cursor: "old/+==", Plan: &r.Need, Positions: &kbwire.PositionState{Anchors: []kbwire.PositionAnchor{{Pos: 42, Mine: true}}}}
	if err := a.PutHistoryState(id, st); err != nil {
		t.Fatal(err)
	}
	other := st
	other.Connector = "other"
	if err := a.PutHistoryState(id, other); !errors.Is(err, kb.ErrHistoryNotApproved) {
		t.Fatalf("checkpoint owner changed: %v", err)
	}
	h.s.ui = nil
	day := now.Format(time.DateOnly)
	if _, err := os.Stat(filepath.Join(h.data, kb.KindChat, id, "messages", day+".md")); err != nil {
		t.Fatal(err)
	}
	got, _, _, err := h.e.Day(id, day)
	if err != nil || len(got) != 1 || !strings.HasSuffix(got[0].Text, ": kept") {
		t.Fatalf("day %+v, %v", got, err)
	}
	restored, ok, err := h.e.Store.HistoryState(id)
	if err != nil || !ok || restored.Cursor != st.Cursor || restored.Positions == nil || len(restored.Positions.Anchors) != 1 || restored.Positions.Anchors[0].Pos != 42 {
		t.Fatalf("lost checkpoint: %+v, %v", restored, err)
	}
}

func TestHistoryAssetsApplyBackDaysAndMediaPolicy(t *testing.T) {
	h, a, r := historyImport(t)
	ctx := t.Context()
	host := knowledgeUIHost{h.s}
	bad := assistantwire.KBHistoryEdit{Items: []assistantwire.KBHistoryItem{{ID: "unlisted", Read: true, Store: true}}}
	if err := host.EditHistory(ctx, r.Source, bad); !errors.Is(err, kb.ErrSelection) {
		t.Fatalf("unlisted edit: %v", err)
	}
	days := 2
	edit := assistantwire.KBHistoryEdit{SetBackDays: true, BackDays: &days}
	if err := host.EditHistory(ctx, r.Source, edit); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Authorize(ctx, r); !errors.Is(err, kbwire.ErrHistoryReadChanged) {
		t.Fatalf("stale read: %v", err)
	}
	r.Need = a.Selection().Need(r.Source, r.Chat)
	if r.Need.Days != days {
		t.Fatalf("read horizon %+v", r.Need)
	}
	yesterday := time.Now().In(a.Zone()).AddDate(0, 0, -1)
	now := time.Date(yesterday.Year(), yesterday.Month(), yesterday.Day(), 12, 0, 0, 0, a.Zone())
	batch := []kbwire.SourceMessage{
		{At: a.CutoffFor(days).Add(-time.Hour), ID: "1", Type: "IMAGE", Media: []string{"expired"}},
		{At: now, ID: "2", Type: "IMAGE", Media: []string{"valid.png"}},
		{At: now.Add(time.Minute), ID: "3", Type: "IMAGE", Media: []string{"invalid"}},
	}
	calls := 0
	window := assistantwire.KBHistoryWindow{Download: func(_ context.Context, ref string) (connectorwire.Media, error) {
		calls++
		if ref == "expired" {
			t.Fatal("expired image was requested")
		}
		mime := "image/png"
		if ref == "invalid" {
			mime = "text/plain"
		}
		return connectorwire.Media{Mime: mime, Data: []byte(ref)}, nil
	}}
	h.f.hello.KB.History.Sources[0].Media = assistantwire.KBHistoryMediaOff
	if _, err := a.WriteHistory(ctx, r, batch, window); !errors.Is(err, kb.ErrHistoryNotApproved) || calls != 0 {
		t.Fatalf("media disabled: %d calls, %v", calls, err)
	}
	h.f.hello.KB.History.Sources[0].Media = assistantwire.KBHistoryMediaOn
	if n, err := a.WriteHistory(ctx, r, batch, window); err != nil || n != 2 || calls != 2 {
		t.Fatalf("wrote %d, %d calls, %v", n, calls, err)
	}
	raw, err := os.ReadFile(filepath.Join(h.data, kb.KindChat, "example-thread", "messages", now.Format(time.DateOnly)+".md"))
	if err != nil || strings.Count(string(raw), "attachments/by-hash/") != 1 {
		t.Fatalf("archive %q, %v", raw, err)
	}
	h.s.ui = nil
	if err := host.EditHistory(ctx, r.Source, edit); !errors.Is(err, kb.ErrHistoryNotApproved) {
		t.Fatalf("disabled edit: %v", err)
	}
}
