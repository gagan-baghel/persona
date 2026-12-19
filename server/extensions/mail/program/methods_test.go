package program

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestArchiveWithoutAccountsReturnsOriginalCursor(t *testing.T) {
	s, err := newTestService(t.TempDir(), newMemRecords())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, cursor := range []string{"", `{ "acc1": 12, "acc1#v": 7 }`, "unreadable"} {
		out, err := s.changes(t.Context(), wire.ConnectorChangesParams{Cursor: cursor})
		if err != nil || out.Next != cursor || len(out.Batches) != 0 || out.More {
			t.Fatalf("checkpoint %q changed: %+v %v", cursor, out, err)
		}
	}
}

func TestConcurrentUnknownSMTPResultReplaysReceipt(t *testing.T) {
	s, err := newTestService(t.TempDir(), newMemRecords())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.ImportAccount([]byte(`{"id":"one","email":"one@example.com","auth":"password","provider":"imap"}`))
	if err != nil {
		t.Fatal(err)
	}
	var attempts atomic.Int32
	s.sendMail = func(context.Context, *MailAccount, string, []string, []byte) error {
		attempts.Add(1)
		return ErrMaybeSent
	}
	run := s.Methods()
	p := mailwire.Apply{ConnectorDoParams: wire.ConnectorDoParams{Contribution: id, Name: ToolSend, Args: json.RawMessage(`{"account_id":"one","to":[{"email":"to@example.com"}],"text":"example"}`)}}
	call := func() (mailwire.Result, error) {
		raw, err := json.Marshal(p)
		if err != nil {
			return mailwire.Result{}, err
		}
		v, err := run(t.Context(), "actions.do", raw)
		if err != nil {
			return mailwire.Result{}, err
		}
		result, ok := v.(mailwire.Result)
		if !ok {
			return mailwire.Result{}, errors.New("unexpected action result")
		}
		return result, nil
	}
	if _, err = call(); err == nil || attempts.Load() != 0 {
		t.Fatal("accepted an untracked write")
	}
	p.RequestID = "one-request"
	var group sync.WaitGroup
	var results [8]mailwire.Result
	for i := range results {
		group.Go(func() {
			result, err := call()
			if err != nil {
				t.Error(err)
				return
			}
			results[i] = result
		})
	}
	group.Wait()
	if attempts.Load() != 1 {
		t.Fatalf("SMTP submissions %d", attempts.Load())
	}
	for _, r := range results {
		if !r.Failed || r.MessageRef == "" || r.MessageRef != results[0].MessageRef || !strings.Contains(r.Text, "maybe_sent") || !strings.Contains(r.Text, r.MessageRef) {
			t.Fatalf("unexpected receipt %+v", r)
		}
	}
}
