package historyconsentadapt_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb/historyconsent/historyconsentadapt"
)

// The plan JSON is the pre-K2 plan-<source>.json shape (kbhistory.Plan with kb.ReadPlan approvals): existing plans
// must restore, and what the adapter writes must keep the same keys so a rollback to the built-in driver reads it.
const oldPlanJSON = `{
  "source": "chat",
  "generated_at": "2026-11-08T10:00:00Z",
  "approved_at": "2026-11-08T10:01:00Z",
  "chats": [
    {"id":"d1","name":"Direct","kind":"dm","estimate":12},
    {"id":"g1","name":"Group","kind":"group","muted":true,"estimate":9000,"filed_as":"posts"}
  ],
  "approved": {
    "d1": {"read":true,"whole":true,"days":365},
    "g1": {"read":true,"personal":true,"mine":true,"context":3,"days":90}
  },
  "approved_unlisted": {"read":true,"personal":true,"mentions":true,"days":90}
}
`

func TestPlanRecordOldShapeRoundTrip(t *testing.T) {
	var rec historyconsentadapt.Record
	if err := json.Unmarshal([]byte(oldPlanJSON), &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Source != "chat" || rec.ApprovedAt == nil || !rec.ApprovedAt.Equal(time.Date(2026, 11, 8, 10, 1, 0, 0, time.UTC)) {
		t.Fatalf("record times/source: %+v", rec)
	}
	if len(rec.Chats) != 2 || rec.Chats[1].FiledAs != "posts" || !rec.Chats[1].Muted {
		t.Fatalf("chats: %+v", rec.Chats)
	}
	if rec.Approved["d1"].Days != 365 || !rec.Approved["g1"].Mine || rec.ApprovedUnlisted == nil || !rec.ApprovedUnlisted.Mentions {
		t.Fatalf("approvals: %+v %+v %+v", rec.Approved["d1"], rec.Approved["g1"], rec.ApprovedUnlisted)
	}
	p, err := historyconsentadapt.RestorePlan(rec)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !p.IsApproved() || p.ID().Wire() != "chat" {
		t.Fatalf("restored plan approved=%v id=%s", p.IsApproved(), p.ID().Wire())
	}
	out := historyconsentadapt.StorePlan(p)
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"source":"chat"`, `"generated_at":"2026-11-08T10:00:00Z"`, `"approved_at":"2026-11-08T10:01:00Z"`,
		`"id":"d1"`, `"filed_as":"posts"`, `"approved"`, `"approved_unlisted"`, `"days":365`, `"context":3`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("stored plan JSON missing %s in %s", want, raw)
		}
	}

	// File round-trip through the adapter in a real history directory.
	data := t.TempDir()
	if err := historyconsentadapt.SaveRecord(data, out); err != nil {
		t.Fatal(err)
	}
	loaded, err := historyconsentadapt.LoadRecord(data, "chat")
	if err != nil {
		t.Fatal(err)
	}
	var got historyconsentadapt.Record
	loaded.Match(func(r historyconsentadapt.Record) { got = r }, func() { t.Fatal("plan option none") })
	if got.Source != "chat" || len(got.Chats) != 2 || got.Approved["g1"].Context != 3 {
		t.Fatalf("file round-trip: %+v", got)
	}
	if none, err := historyconsentadapt.LoadRecord(data, "missing"); err != nil || !none.IsNone() {
		t.Fatalf("missing plan: opt=%v err=%v", none, err)
	}
}

func TestStopRecordLenientReading(t *testing.T) {
	data := t.TempDir()
	// Structured STOP written by the driver/tool.
	if err := historyconsentadapt.WriteStop(data, assistantwire.KBHistoryStop{
		At: time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC), Code: "asked", By: "tool",
	}); err != nil {
		t.Fatal(err)
	}
	stop, err := historyconsentadapt.ReadStop(data)
	if err != nil || stop.IsNone() {
		t.Fatalf("read stop: opt=%v err=%v", stop, err)
	}
	var s assistantwire.KBHistoryStop
	stop.Match(func(v assistantwire.KBHistoryStop) { s = v }, func() {})
	if s.Code != "asked" || s.By != "tool" || !s.At.Equal(time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("structured stop: %+v", s)
	}
	if err := historyconsentadapt.RemoveStop(data); err != nil {
		t.Fatal(err)
	}
	if stop, err := historyconsentadapt.ReadStop(data); err != nil || !stop.IsNone() {
		t.Fatalf("after remove: opt=%v err=%v", stop, err)
	}

	// A STOP a person wrote by hand as plain words is still a stop_file with the words clipped.
	histDir := filepath.Join(data, "history")
	if err := os.MkdirAll(histDir, 0o700); err != nil {
		t.Fatal(err)
	}
	words := strings.Repeat("x", 250)
	if err := os.WriteFile(filepath.Join(histDir, "STOP"), []byte(words), 0o600); err != nil {
		t.Fatal(err)
	}
	stop, err = historyconsentadapt.ReadStop(data)
	if err != nil || stop.IsNone() {
		t.Fatalf("hand stop: opt=%v err=%v", stop, err)
	}
	stop.Match(func(v assistantwire.KBHistoryStop) {
		if v.Code != "stop_file" || len(v.Text) != 200 {
			t.Fatalf("hand stop view: %+v", v)
		}
	}, func() { t.Fatal("hand stop missing") })
}
