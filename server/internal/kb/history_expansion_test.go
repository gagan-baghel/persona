package kb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

func TestHistoryListingExpansion(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		keep       bool
	}{
		{"discovered", HistoryUnlisted, true}, {"listed", "group", true}, {"whole", "dm", false},
		{"override", "group", false}, {"previously excluded", "group", false}, {"wider horizon", "group", false},
		{"missing scope", "group", false}, {"other filing", "group", false}, {"mixed", "group", false},
		{"larger context", "group", false}, {"larger mention context", "group", false}, {"include bot senders", "group", false},
		{"whole scope", "group", false}, {"excluded during refresh", "group", true},
		{"stopgap", "group", true}, {"raw listing", "group", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			days := 7
			sel := Defaults()
			sel.History = map[string]HistorySelection{"chat": {BackDays: &days}}
			switch tc.name {
			case "include bot senders":
				sel.Messages.Rules[RuleMentions] = MessageRule{On: true, IgnoreBotSenders: boolp(true)}
			case "whole scope":
				sel.Messages.Rules[RuleGroup] = MessageRule{On: true}
			}
			st, e := selEngine(t, &sel)
			assets := e.HistoryAssets(func(context.Context, string, bool) bool { return true })
			p, _, err := assets.LoadPlan("chat")
			if err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			chat := connectorwire.HistoryChat{ID: "next", Kind: tc.kind}
			list := []connectorwire.HistoryChat{{ID: "first", Kind: "dm"}}
			if tc.name == "previously excluded" {
				sel.SetItem(SelectionItem{Source: "chat", Kind: ItemChat, ID: "next"})
				list = append(list, chat)
			}
			if err := p.Regenerate(list, now); err != nil {
				t.Fatal(err)
			}
			if _, err := p.Approve(now); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(st.Dir, "history", "plan-chat.json")
			read := func() map[string]json.RawMessage {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				var record map[string]json.RawMessage
				if err := json.Unmarshal(raw, &record); err != nil {
					t.Fatal(err)
				}
				return record
			}
			before := read()
			if tc.name == "whole scope" && !bytes.Contains(before["approved_unlisted"], []byte(`"whole": true`)) {
				t.Fatal("expected whole discovery scope")
			}
			added := []connectorwire.HistoryChat{chat}
			switch tc.name {
			case "previously excluded":
				sel.RemoveItem("chat", ItemChat, "next")
			case "override":
				sel.SetItem(SelectionItem{Source: "chat", Kind: ItemChat, ID: "next", Read: true})
			case "larger mention context":
				sel.Messages.Rules[RuleMentions] = MessageRule{On: true, Context: intp(2)}
			case "larger context":
				sel.Messages.Rules[RuleMine] = MessageRule{On: true, Context: intp(60)}
			case "include bot senders":
				sel.Messages.Rules[RuleMentions] = MessageRule{On: true}
			case "whole scope":
				sel.Messages.Rules[RuleGroup] = MessageRule{}
			case "wider horizon":
				days++
			case "other filing":
				added[0].Source = "other"
			case "mixed":
				added = append(added, connectorwire.HistoryChat{ID: "direct", Kind: "dm"})
			case "missing scope":
				delete(before, "approved_unlisted")
				raw, err := json.Marshal(before)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
			p, _, err = assets.LoadPlan("chat")
			if err != nil {
				t.Fatal(err)
			}
			if tc.name == "raw listing" {
				if err := p.RecordChats(added, now); err != nil {
					t.Fatal(err)
				}
				if w, err := p.Check(); err != nil || !w.Changed {
					t.Fatalf("raw listing granted consent: %+v %v", w, err)
				}
				return
			}
			reads := 0
			e.Selection = func() *Selection { reads++; return &sel }
			if err := p.Regenerate(added, now.Add(time.Minute)); err != nil {
				t.Fatal(err)
			}
			if reads != 0 {
				t.Fatal("listing evaluated rules before review")
			}
			switch tc.name {
			case "excluded during refresh":
				sel.SetItem(SelectionItem{Source: "chat", Kind: ItemChat, ID: "next"})
			case "stopgap":
				original := sel
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				sel = KeepEverything()
				if n, err := p.Review(true); n != 0 || !errors.Is(err, ErrHistorySelectionUnavailable) {
					t.Fatalf("stopgap: %d, %v", n, err)
				}
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, got) {
					t.Fatalf("stopgap changed stored plan: %v", err)
				}
				sel = original
				reads = 0
			}
			n, err := p.Review(true)
			if reads != 1 {
				t.Fatalf("selection reads = %d", reads)
			}
			if err != nil || (n == 0) != tc.keep {
				t.Fatalf("revoked %d, error %v", n, err)
			}
			after := read()
			if !tc.keep {
				if after["approved_at"] != nil || after["approved"] != nil || after["approved_unlisted"] != nil {
					t.Fatal("retained approval")
				}
				return
			}
			if len(after) != len(before) || string(before["approved_at"]) != string(after["approved_at"]) || string(before["approved_unlisted"]) != string(after["approved_unlisted"]) {
				t.Fatal("changed approval metadata")
			}
			if tc.name == "excluded during refresh" {
				var approvals map[string]ReadPlan
				if err := json.Unmarshal(after["approved"], &approvals); err != nil {
					t.Fatal(err)
				}
				if _, ok := approvals[chat.ID]; ok {
					t.Fatal("excluded chat inherited approval")
				}
				sel.RemoveItem("chat", ItemChat, chat.ID)
				if w, err := p.Check(); err != nil || !w.Changed {
					t.Fatalf("removing exclusion bypassed approval: %+v %v", w, err)
				}
				return
			}
			for _, c := range []connectorwire.HistoryChat{list[0], chat} {
				req := assistantwire.KBHistoryRead{Source: "chat", Chat: c, Need: assets.Selection().Need("chat", c)}
				if _, err := assets.Authorize(t.Context(), req); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
