package screencard

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/screen"
)

func TestRateLimitCardAndRefusal(t *testing.T) {
	text := fixture(t, "codex-0.175-rate-limit-picker.txt")
	parsed := screen.ParseDialog(text)
	target := proto.Session{MachineID: "box", SessionID: "worker", Agent: "codex", Status: proto.StatusBlocked}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		d := Dialog(text, parsed.Rev, lang)
		ix := Interaction("box", target, text, d, time.Now())
		if ix.Kind != proto.IxScreen || ix.TerminalOnly || len(d.Options) != 3 || d.Options[2].Detail == "" {
			t.Fatalf("card: %+v", ix)
		}
		for _, o := range d.Options {
			p, err := Answer("worker", d, proto.Resolution{Option: o.Key})
			if err != nil || p["rev"] != parsed.Rev || p["option"] != o.Key {
				t.Fatalf("answer: %v %v", p, err)
			}
		}
		b := platformtest.NewBase(t)
		b.SetHello(assistantwire.Hello{Locale: string(lang)})
		b.HandleCalls(func(_ context.Context, machine, method string, params any) (any, error) {
			if machine != "box" || method != "session.screen" {
				t.Fatalf("unexpected call %s %s", machine, method)
			}
			return map[string]any{"text": text}, nil
		})
		err := Refusal(t.Context(), b, target, &rpc.Error{Code: "dialog_open", Message: "generic", Data: json.RawMessage(`{"delivered":"none"}`)})
		var re *rpc.Error
		if !errors.As(err, &re) || !strings.Contains(re.Message, "worker") || !strings.Contains(re.Message, parsed.Question) {
			t.Fatalf("refusal: %v", err)
		}
		var data map[string]any
		if json.Unmarshal(re.Data, &data) != nil || data["delivered"] != "none" || data["machine_id"] != "box" || data["session_id"] != "worker" {
			t.Fatalf("context: %s", re.Data)
		}
	}
}
