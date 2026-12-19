package kbtools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/kb"
)

type syncFixture struct{}

func (syncFixture) KBSyncIncidents(context.Context) ([]connectorwire.SyncIncident, error) {
	return []connectorwire.SyncIncident{{Source: "example", Health: connectorwire.SyncHealth{Subject: "private-subject", Channel: "docs", State: connectorwire.SyncHealthy, Pending: new(3), Coverage14d: new(0.75), Livelock: new(true), LastSuccessAt: time.Now().Add(-15 * time.Minute)}}}, nil
}

func TestSearchCompleteness(t *testing.T) {
	h := newHost(t)
	for _, id := range []string{"one", "two"} {
		if err := h.e.Store.PutItem(&kb.Item{Kind: kb.KindDoc, ID: id, Title: "CoverageToken", BodyState: "pending_sync"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range []string{`{"query":"CoverageToken","limit":1}`, `{"query":"CoverageToken","kind":"docs","limit":1}`} {
		out, err := NewWithSync(h, syncFixture{}).Tool(context.Background(), "kb_search", json.RawMessage(args))
		head, _, ok := strings.Cut(out, "\n")
		if err != nil || !ok || !json.Valid([]byte(head)) || strings.Contains(head, "private-subject") {
			t.Fatal(out, err)
		}
		for _, want := range []string{`"truncated_by_limit":true`, `"total_candidates":2`, `"matched_bodyless":[`, `"one"`, `"two"`, `"pending":3`, `"lag_minutes":15`, `"coverage_14d":0.75`, `"livelock":true`, `"index_ready":`} {
			if !strings.Contains(head, want) {
				t.Fatal(head, want)
			}
		}
	}
}

type failingSync struct{}

func (failingSync) KBSyncIncidents(context.Context) ([]connectorwire.SyncIncident, error) {
	return []connectorwire.SyncIncident{{Source: "example", Health: connectorwire.SyncHealth{State: "untrusted"}}}, context.Canceled
}

func TestSyncWarningFailureShape(t *testing.T) {
	h := newHost(t)
	c := NewWithSync(h, failingSync{})
	rows := c.warnings(context.Background())
	if len(rows) != 1 || rows[0]["health"] != "unknown" {
		t.Fatal(rows)
	}
	for _, key := range []string{"source", "health", "lag_minutes", "pending", "channel", "coverage_14d", "livelock"} {
		if _, ok := rows[0][key]; !ok {
			t.Fatal(key, rows)
		}
	}
	h.outward = true
	if got := c.warnings(context.Background()); len(got) > 0 {
		t.Fatal(got)
	}
}
