package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestOwnerEveryPageIsReadWithSeveralReaders(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(24*time.Hour)
	pages := &ownerPages{items: map[string][]proto.Item{}}
	var targets []ownerTarget
	const messages = 20
	for _, m := range []string{"one", "two"} {
		var items []proto.Item
		for i := 1; i <= messages; i++ {
			items = append(items, ownerText(i, from.Add(time.Duration(i)*time.Minute),
				fmt.Sprintf("Owner message %02d %s", i, strings.Repeat("about the release plan ", 20))))
		}
		pages.items[m+"/a"] = items
		targets = append(targets, ownerTarget{machine: m, machineName: m, session: "a", title: "A"})
	}
	sc := ownerScanBounded(context.Background(), targets, from, until, pages.read, nil, 100, 2, ownerLineWordsMax, ownerRetainBytes)
	if sc.limited || len(sc.lines) != 2*messages {
		t.Fatalf("lines=%d want %d; limited=%v gaps=%v/%v", len(sc.lines), 2*messages, sc.limited, sc.unread, sc.incomplete)
	}
	if len(sc.unread)+len(sc.incomplete) != 0 {
		t.Fatalf("complete reads marked partial: %v / %v", sc.unread, sc.incomplete)
	}
}

func TestOwnerOversizedLineKeepsItsRowAndSender(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(24*time.Hour)
	ending := "and only the sending Agent's call carries this ending."
	huge := strings.Repeat("y", 200<<10) + " " + ending
	pages := map[string]ownerPage{
		"big": {Items: []proto.Item{
			ownerText(1, from.Add(time.Minute), "First ordinary message in the big session."),
			ownerText(2, from.Add(2*time.Minute), huge),
			ownerText(3, from.Add(3*time.Minute), "Third ordinary message after the oversized one."),
		}},
		// The sender's call carries only the line's last run of words, which lies past the kept prefix.
		"sender": {Items: []proto.Item{ownerToolUse(1, from.Add(time.Minute), "Bash", map[string]any{"command": "herdr prompt p1 '" + ending + "'"})}},
		"quiet":  {Items: []proto.Item{ownerText(1, from.Add(time.Minute), "Quiet computer still read completely.")}},
	}
	read := func(_ context.Context, m, _ string, _ int) (ownerPage, error) { return pages[m], nil }
	targets := []ownerTarget{
		{machine: "big", machineName: "Big", session: "a", title: "A"},
		{machine: "sender", machineName: "Sender", session: "s", title: "S"},
		{machine: "quiet", machineName: "Quiet", session: "b", title: "B"},
	}
	sc := ownerScanBounded(context.Background(), targets, from, until, read, nil, 100, 1, 4096, ownerRetainBytes)
	if len(sc.lines) != 4 || len(sc.unread)+len(sc.incomplete) != 0 || sc.limited {
		t.Fatalf("lines=%d gaps=%v/%v limited=%v; an oversized line must be kept without a gap",
			len(sc.lines), sc.unread, sc.incomplete, sc.limited)
	}
	for _, l := range sc.lines {
		if v := l.verdict; l.seq == 2 && l.machine == "big" {
			if len(v.words) > ownerEvidenceMax || len([]rune(v.text)) > ownerTextMax+1 {
				t.Fatalf("the oversized line kept %d bytes of words and %d runes of text", len(v.words), len([]rune(v.text)))
			}
			if n := ownerLineBytes(l, ownerRetainBytes); n > len(huge)/4 {
				t.Fatalf("the oversized line is charged %d bytes of its %d", n, len(huge))
			}
		}
	}
	rows := ownerRowsOf(sc, nil, nil, time.UTC)
	var found bool
	for _, r := range rows {
		if r.Machine == "Big" && strings.HasPrefix(r.Text, "yyyy") {
			found = true
			if r.Source != ownerSourceAgent || len([]rune(r.Text)) != ownerTextMax+1 {
				t.Fatalf("oversized row: source %s, %d runes", r.Source, len([]rune(r.Text)))
			}
		}
	}
	if !found || len(rows) != 4 {
		t.Fatalf("rows %d, oversized row found %v", len(rows), found)
	}
}

func TestOwnerOversizedPageStopsOnlyItsSession(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(time.Hour)
	h := (&fakeHost{owners: true, pages: &ownerPages{items: map[string][]proto.Item{
		"big/a":   {ownerText(1, from.Add(time.Minute), strings.Repeat("x", ownerReadPageBytes+1))},
		"quiet/b": {ownerText(1, from.Add(time.Minute), "Quiet line.")},
	}}}).start(t)
	r := New(h)
	defer r.Close()
	// Through the host's call, as a real read decodes it: the refusal still names the response limit.
	if _, err := r.readPage(context.Background(), "big", "a", 0); !errors.Is(err, errOwnerPageBytes) {
		t.Fatalf("the host call lost the page-size refusal: %v", err)
	}
	targets := []ownerTarget{
		{machine: "big", machineName: "Big", session: "a", title: "A"},
		{machine: "quiet", machineName: "Quiet", session: "b", title: "B"},
	}
	sc := ownerScanBounded(context.Background(), targets, from, until, r.readPage, nil, 20, 1,
		ownerLineWordsMax, ownerRetainBytes)
	if len(sc.lines) != 1 || sc.lines[0].machine != "quiet" {
		t.Fatalf("other computer did not finish: %+v", sc.lines)
	}
	if len(sc.unread) != 1 || sc.unread[0].text != "Big: not read (a page larger than the read limit was skipped)" {
		t.Fatalf("oversized page gap: %v", sc.unread)
	}
	if len(sc.incomplete) != 0 {
		t.Fatalf("an oversized page added another gap: %v", sc.incomplete)
	}
}

func TestOwnerParallelScanMatchesSerial(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		from, until := ownerT0, ownerT0.Add(time.Hour)
		words := "Please check the exact message that this other session has sent."
		at := from.Add(5 * time.Minute)
		targets := []ownerTarget{
			{machine: "receiver", machineName: "Receiver", session: "r"},
			{machine: "first", machineName: "First", session: "a"},
			{machine: "last", machineName: "Last", session: "b"},
		}
		pages := map[string]ownerPage{
			"receiver": {Items: []proto.Item{ownerText(1, at, words), ownerText(2, at.Add(time.Second), "A second distinct message for the next cursor."), ownerText(3, at.Add(2*time.Second), "A third distinct message for the last page.")}},
			"first":    {Items: []proto.Item{ownerToolUse(1, at.Add(-time.Minute), "send", map[string]any{"text": words})}},
			"last":     {Items: []proto.Item{ownerToolUse(1, at.Add(-time.Minute), "send", map[string]any{"text": words})}},
		}
		// Unrelated calls the still-unread last session might need: about 3 MiB charged, over the small cap below.
		for i := range 200 {
			pages["first"] = ownerPage{Items: append(pages["first"].Items, ownerToolUse(i+2, at.Add(-30*time.Second),
				"Bash", map[string]any{"command": fmt.Sprintf("pad %d %s", i, strings.Repeat("p", 8<<10))}))}
		}
		read := func(_ context.Context, m, _ string, _ int) (ownerPage, error) {
			if m == "first" {
				time.Sleep(3 * time.Millisecond) // sleep-ok: advances only the synctest clock, never wall time
			}
			return pages[m], nil
		}
		for _, retain := range []int{ownerRetainBytes, 1 << 20} {
			serial := ownerScanBounded(context.Background(), targets, from, until, read, nil, 10, 1, ownerLineWordsMax, retain)
			parallel := ownerScanBounded(context.Background(), targets, from, until, read, nil, 10, ownerReaders, ownerLineWordsMax, retain)
			if serial.limited != (retain < ownerRetainBytes) {
				t.Fatalf("retain %d: limited=%v; the small cap must really be reached", retain, serial.limited)
			}
			if !reflect.DeepEqual(serial, parallel) {
				t.Fatalf("parallel scan differs from serial: %+v / %+v", serial, parallel)
			}
			a, b := ownerRowsOf(serial, nil, nil, time.UTC), ownerRowsOf(parallel, nil, nil, time.UTC)
			aj, _ := json.Marshal(a)
			bj, _ := json.Marshal(b)
			if string(aj) != string(bj) {
				t.Fatalf("row JSON differs: %s / %s", aj, bj)
			}
			_, ac := ownerPageOf(a, 0, 1, ownerPageBytes)
			_, bc := ownerPageOf(b, 0, 1, ownerPageBytes)
			if ac != bc {
				t.Fatalf("cursors differ: %q / %q", ac, bc)
			}
		}
	})
}

func TestOwnerScanCompactsRowsAndProofs(t *testing.T) {
	from, until := ownerT0, ownerT0.Add(time.Hour)
	words := "These are enough words to establish a sender from another computer."
	at := from.Add(5 * time.Minute)
	line := ownerText(1, at, words)
	line.ToolInput = json.RawMessage(`{"unused":"payload"}`)
	line.ToolName = "not used by a user row"
	pages := map[string]ownerPage{
		"receiver": {Items: []proto.Item{line, ownerText(2, at, "/skip-command"), {ID: "image", Seq: 3, TS: at, Role: "user", Kind: proto.KindImage}}},
		"sender": {Items: []proto.Item{
			ownerToolUse(1, at.Add(-2*time.Minute), "old", map[string]any{"text": words}),
			ownerToolUse(2, at.Add(-time.Minute), "latest", map[string]any{"text": words}),
			ownerToolUse(3, at.Add(-time.Minute), "unrelated", map[string]any{"text": "not evidence for any line"}),
		}},
	}
	read := func(_ context.Context, m, _ string, _ int) (ownerPage, error) { return pages[m], nil }
	sc := ownerScanTargets(context.Background(), []ownerTarget{{machine: "receiver", session: "r"}, {machine: "sender", session: "s"}}, from, until, read, nil, 10)
	if len(sc.lines) != 1 || len(sc.evidence.calls) != 0 || len(sc.evidence.proofs) != 1 {
		t.Fatalf("not compact: %+v", sc)
	}
	for _, c := range sc.evidence.proofs {
		if c.name != "latest" || c.words != "" {
			t.Fatalf("wrong proof: %+v", c)
		}
	}
	rows := ownerRowsOf(sc, nil, nil, time.UTC)
	if len(rows) != 1 || rows[0].Source != ownerSourceAgent || !strings.Contains(rows[0].Why, "latest") {
		t.Fatalf("source changed: %+v", rows)
	}
}

func TestOwnerByteAccountingIncludesOmittedFields(t *testing.T) {
	it := ownerText(1, ownerT0, "small")
	small := ownerSize(it, ownerReadPageBytes)
	it.RawTextSHA256 = strings.Repeat("x", 4096)
	if got := ownerSize(it, ownerReadPageBytes); got < small+4096 {
		t.Fatalf("JSON-omitted storage escaped accounting: %d", got)
	}
}

func TestOwnerPageRejectsOversizedResponseBeforeDecoding(t *testing.T) {
	var page ownerPage
	err := json.Unmarshal([]byte(`{"items":[],"ignored":"`+strings.Repeat("x", ownerReadPageBytes)+`"}`), &page)
	if err != errOwnerPageBytes || page.Items != nil {
		t.Fatalf("oversized response decoded: %v", err)
	}
}
