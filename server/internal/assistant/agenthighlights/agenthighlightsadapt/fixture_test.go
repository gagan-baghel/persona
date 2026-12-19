package agenthighlightsadapt_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/agenthighlights/agenthighlightsadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/clock/clocktest"
	"github.com/nwverse/persona/server/internal/proto"
)

type fixtureRecord struct {
	Session           proto.Session `json:"session"`
	SeenAt            time.Time     `json:"seen_at,omitzero"`
	LastOpenedAt      time.Time     `json:"last_opened_at,omitzero"`
	LastUserMsgAt     time.Time     `json:"last_user_msg_at,omitzero"`
	OpenEMA           float64       `json:"open_ema,omitempty"`
	Muted             bool          `json:"muted,omitempty"`
	PinSession        bool          `json:"pin_session,omitempty"`
	PinSpace          bool          `json:"pin_space,omitempty"`
	Folded            bool          `json:"folded,omitempty"`
	HiddenByDirectory bool          `json:"hidden_by_directory,omitempty"`
	IsBotmux          bool          `json:"is_botmux,omitempty"`
	ShowBotmux        bool          `json:"show_botmux,omitempty"`
	TodoOpen          bool          `json:"todo_open,omitempty"`
	TodoUrgent        bool          `json:"todo_urgent,omitempty"`
	TodoTitle         string        `json:"todo_title,omitempty"`
	DirectionMember   bool          `json:"direction_member,omitempty"`
	DirectionTitle    string        `json:"direction_title,omitempty"`
	Supervised        bool          `json:"supervised,omitempty"`
	External          bool          `json:"external,omitempty"`
}

type fixtureFile struct {
	Version int `json:"version"`
	Cases   []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Input       struct {
			Now     time.Time       `json:"now"`
			Records []fixtureRecord `json:"records"`
		} `json:"input"`
		Expected json.RawMessage `json:"expected"`
	} `json:"cases"`
}

func TestRankingFixtures(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "..", "spec", "fixtures", "agent-highlights", "ranking.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}
	var ff fixtureFile
	if err := json.Unmarshal(raw, &ff); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if len(ff.Cases) == 0 {
		t.Fatal("fixture has no cases")
	}
	for _, tc := range ff.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			records := make([]agenthighlightsadapt.Record, len(tc.Input.Records))
			for i, r := range tc.Input.Records {
				records[i] = agenthighlightsadapt.Record{
					Session:           r.Session,
					SeenAt:            r.SeenAt,
					LastOpenedAt:      r.LastOpenedAt,
					LastUserMsgAt:     r.LastUserMsgAt,
					OpenEMA:           r.OpenEMA,
					Muted:             r.Muted,
					PinSession:        r.PinSession,
					PinSpace:          r.PinSpace,
					Folded:            r.Folded,
					HiddenByDirectory: r.HiddenByDirectory,
					IsBotmux:          r.IsBotmux,
					ShowBotmux:        r.ShowBotmux,
					TodoOpen:          r.TodoOpen,
					TodoUrgent:        r.TodoUrgent,
					TodoTitle:         r.TodoTitle,
					DirectionMember:   r.DirectionMember,
					DirectionTitle:    r.DirectionTitle,
					Supervised:        r.Supervised,
					External:          r.External,
				}
			}
			got := agenthighlightsadapt.Project(records, clocktest.Fixed(tc.Input.Now).Now())
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("marshal got: %v", err)
			}

			var gotWire, wantWire assistantwire.AgentsHighlights
			if err := json.Unmarshal(gotJSON, &gotWire); err != nil {
				t.Fatalf("unmarshal got wire: %v", err)
			}
			if err := json.Unmarshal(tc.Expected, &wantWire); err != nil {
				t.Fatalf("unmarshal expected wire: %v", err)
			}
			if !reflect.DeepEqual(gotWire, wantWire) {
				prettyGot, _ := json.MarshalIndent(gotWire, "", "  ")
				prettyWant, _ := json.MarshalIndent(wantWire, "", "  ")
				t.Fatalf("wire struct mismatch for %s:\ngot:\n%s\nwant:\n%s", tc.Name, prettyGot, prettyWant)
			}

			// Verify exact top-level, group, and item JSON keys (without comparing proto.Session compatibility internals).
			gotMap := stripSummaryFromWireMap(t, gotJSON)
			wantMap := stripSummaryFromWireMap(t, tc.Expected)
			if !reflect.DeepEqual(gotMap, wantMap) {
				prettyGot, _ := json.MarshalIndent(gotMap, "", "  ")
				prettyWant, _ := json.MarshalIndent(wantMap, "", "  ")
				t.Fatalf("wire JSON envelope mismatch for %s:\ngot:\n%s\nwant:\n%s", tc.Name, prettyGot, prettyWant)
			}
		})
	}
}

func stripSummaryFromWireMap(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("unmarshal map: %v", err)
	}
	if groups, ok := m["groups"].([]any); ok {
		for _, g := range groups {
			gm, _ := g.(map[string]any)
			if items, ok := gm["items"].([]any); ok {
				for _, it := range items {
					im, _ := it.(map[string]any)
					if _, has := im["summary"]; has {
						im["summary"] = "<checked>"
					}
				}
			}
		}
	}
	return m
}
