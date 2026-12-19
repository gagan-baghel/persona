package knowledge

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func requireKBProviderRPCError(t *testing.T, result any, err error, code, message string) {
	t.Helper()
	var re *rpc.Error
	if result != nil || !errors.As(err, &re) || re.Code != code || re.Message != message {
		t.Fatalf("got (%+v, %v), want nil result and %s: %s", result, err, code, message)
	}
}

func TestKBProviderRPCStrictParams(t *testing.T) {
	s := &Component{}
	for _, method := range []string{assistantwire.MethodKBProviderCheckpoint, assistantwire.MethodKBProviderSentMarkers} {
		for _, tc := range []struct {
			name, raw, message string
		}{
			{"non-object", `null`, "expected an object of at most 1 MiB"},
			{"unknown query field", `{"params":{"unknown":true}}`, `json: unknown field "unknown"`},
			{"trailing object", `{} {}`, "expected one object"},
		} {
			t.Run(method+"/"+tc.name, func(t *testing.T) {
				result, handled, err := s.RPCRequest(t.Context(), method, json.RawMessage(tc.raw))
				if !handled {
					t.Fatalf("unhandled %s", method)
				}
				requireKBProviderRPCError(t, result, err, "invalid_params", method+": "+tc.message)
			})
		}
	}
}

func TestKBProviderMarkerPagination(t *testing.T) {
	var rows []kb.DayMessage
	for n := 1; n <= 203; n++ {
		line := kb.DayMessage{N: n, Text: "archived data", SentLedgerID: 41}
		if n%2 == 0 {
			line.SentBy, line.Authored = "assistant", proto.SentAuthoredModel
		}
		if n == 202 {
			line.Authored, line.ToneCard, line.ToneCardVersion = proto.SentAuthoredModelEdited, "warm-brief", 3
		}
		rows = append(rows, line)
	}
	first := kbMarkerPage(rows, 0)
	if len(first.Markers) != 100 || first.NextAfter != 200 || first.Markers[0].N != 2 || first.Markers[99].N != 200 || first.Markers[0].Authored != "model" {
		t.Fatalf("first page %+v", first)
	}
	last := kbMarkerPage(rows, first.NextAfter)
	got, err := json.Marshal(last)
	if err != nil || string(got) != `{"markers":[{"n":202,"sent_by":"assistant","authored":"model_edited","tone_card":"warm-brief","tone_card_version":3}]}` {
		t.Fatalf("last page %s (%v)", got, err)
	}
	exact := kbMarkerPage(rows[:201], 0)
	if len(exact.Markers) != 100 || exact.NextAfter != 0 {
		t.Fatal("an exactly full final page claimed a successor")
	}
	empty, _ := json.Marshal(kbMarkerPage(rows, 202))
	if string(empty) != `{"markers":[]}` {
		t.Fatalf("empty page %s", empty)
	}
}
