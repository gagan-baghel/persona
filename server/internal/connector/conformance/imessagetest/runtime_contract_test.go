package imessagetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
	standard "github.com/nwverse/persona/server/extensions/imessage"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
	"github.com/nwverse/persona/server/internal/imessagewire"
)

func TestReaderRuntimeScope(t *testing.T) {
	r := reader.New(t.TempDir(), "", "launchd", "")
	for _, method := range []string{imessagewire.MethodChats, imessagewire.MethodOlder, imessagewire.MethodChanges, imessagewire.MethodSearch} {
		t.Run(method, func(t *testing.T) {
			check := func(result any, err error) {
				t.Helper()
				var failure *ext.Error
				if result != nil || !errors.As(err, &failure) {
					t.Fatalf("read outside reader scope: %v %v", result, err)
				}
			}
			params := json.RawMessage(`{"id":"imessage"}`)
			check(standard.ServeReader(t.Context(), nil, method, params))
			check(standard.ServeReader(t.Context(), r, method, json.RawMessage(`{"id":"other"}`)))
			check(standard.ServeReader(t.Context(), r, method, json.RawMessage(`{"id":"imessage","keep":"unknown"}`)))
			if runtime.GOOS != "darwin" {
				check(standard.ServeLocal(t.Context(), method, params))
			}
		})
	}
}

func TestReaderResumesArchiveAndSubscriptionHistory(t *testing.T) {
	reader := fixture(t)
	open := func() *Remote {
		return newRemote("mac", "Mac", func(ctx context.Context, method string, params, out any) error {
			raw, err := json.Marshal(params)
			if err != nil {
				return err
			}
			result, err := standard.ServeReader(ctx, reader, method, raw)
			if err != nil {
				return err
			}
			raw, err = json.Marshal(result)
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, out)
		})
	}
	ctx := t.Context()
	first := open()
	batches, next, more, err := first.Changes(ctx, "17", 0)
	if err != nil || next != "22" || more || len(batches) != 1 || len(batches[0].Messages) != 2 {
		t.Fatalf("resume including filtered rows: %+v %q %t %v", batches, next, more, err)
	}
	thread := ID + "-" + batches[0].Chat.ID
	page, err := first.Messages(ctx, thread, 1, "")
	if err != nil || page.Before == "" || len(page.Messages) != 1 || page.Messages[0].ID != "19" {
		t.Fatalf("history: %+v %v", page, err)
	}
	resumed := open()
	if again, cursor, more, err := resumed.Changes(ctx, next, 0); err != nil || len(again) != 0 || cursor != next || more {
		t.Fatalf("checkpoint replayed or lost: %+v %q %t %v", again, cursor, more, err)
	}
	query := wire.ConnectorCatalogCallParams{Tool: "read", Args: json.RawMessage(fmt.Sprintf(`{"chat":%q,"before":%q}`, thread, page.Before))}
	answer, err := resumed.CatalogCall(ctx, query)
	var history struct{ Messages []struct{ ID, Thread string } }
	if err != nil || json.Unmarshal([]byte(answer), &history) != nil || len(history.Messages) != 1 || history.Messages[0].ID != "18" || history.Messages[0].Thread != thread {
		t.Fatalf("subscription lost its history position: %s %v", answer, err)
	}
	resumed.SetAI(false)
	if answer, err := resumed.CatalogCall(ctx, query); answer != "" || !errors.Is(err, standard.ErrNotHanded) {
		t.Fatalf("disabled subscription returned history: %s %v", answer, err)
	}
	if owner, err := resumed.Messages(ctx, thread, 1, page.Before); err != nil || len(owner.Messages) != 1 || owner.Messages[0].ID != "18" {
		t.Fatalf("owner history was hidden: %+v %v", owner, err)
	}
}

func TestReaderRevocationDiscardsInFlightContent(t *testing.T) {
	for _, resume := range []bool{false, true} {
		t.Run(fmt.Sprintf("resume=%t", resume), func(t *testing.T) {
			var remote *Remote
			remote = newRemote("mac", "Mac", func(_ context.Context, method string, params, out any) error {
				if params.(map[string]any)["keep"] != KeepContacts {
					t.Fatalf("unscoped request: %v", params)
				}
				remote.SetAI(false)
				if resume {
					remote.SetAI(true)
				}
				if method == imessagewire.MethodChanges {
					return json.Unmarshal([]byte(`{"next":"42","more":true,"batches":[{"chat":{"id":"imessage-0123456789ab"}}]}`), out)
				}
				return json.Unmarshal([]byte(olderPage), out)
			})
			batches, next, more, err := remote.Changes(t.Context(), "17", 0)
			if len(batches) != 0 || next != "17" || more || !errors.Is(err, standard.ErrNotHanded) {
				t.Errorf("retired archive page: %+v %q %t %v", batches, next, more, err)
			}
			remote.SetAI(true)
			query := wire.ConnectorCatalogCallParams{Tool: "read", Args: json.RawMessage(`{"chat":"imessage-0123456789ab"}`)}
			if answer, err := remote.CatalogCall(t.Context(), query); answer != "" || err == nil {
				t.Errorf("retired subscription returned history: %s %v", answer, err)
			}
		})
	}
}

func TestReaderRejectsBrokenCheckpoint(t *testing.T) {
	for _, response := range []string{`{}`, `{"next":"bad"}`, `{"next":"16"}`, `{"next":"17","more":true}`} {
		remote, _ := personaRemote(t, map[string]string{imessagewire.MethodChanges: response})
		batches, next, more, err := remote.Changes(t.Context(), "17", 0)
		if err == nil || len(batches) != 0 || next != "17" || more {
			t.Errorf("accepted %s: batches=%v next=%q more=%t err=%v", response, batches, next, more, err)
		}
	}
}

func TestReaderAllowsFinalPageRedelivery(t *testing.T) {
	remote, _ := personaRemote(t, map[string]string{imessagewire.MethodChanges: `{"next":"17","batches":[{"chat":{"id":"imessage-0123456789ab"},"messages":[{"id":"17"}]}]}`})
	batches, next, more, err := remote.Changes(t.Context(), "17", 0)
	if err != nil || len(batches) != 1 || next != "17" || more {
		t.Fatalf("could not settle an already committed page: %+v %q %t %v", batches, next, more, err)
	}
}
