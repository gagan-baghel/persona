package program

import (
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

// A parsed Date takes precedence over INTERNALDATE, both are UTC on the wire.
// A missing or malformed Date leaves the envelope date at its zero value.
func TestHistoricalMessageDate(t *testing.T) {
	srv := newTestIMAP(t)
	s := newServiceWithAccount(t, srv)
	uid := srv.appendMessage(t, "INBOX", rawMessage("plan", "sender@example.com", "body"))
	msg, err := s.GetMessage(t.Context(), "acc_test", uint32(uid), "INBOX")
	if err != nil {
		t.Fatal(err)
	}
	if msg.Date != "2006-01-02T22:04:05Z" || msg.MessageID != "plan@example.com" || msg.UID != uint32(uid) {
		t.Fatalf("date %q, message %q, uid %d", msg.Date, msg.MessageID, msg.UID)
	}
	internal := time.Date(2026, 1, 1, 1, 2, 3, 0, time.FixedZone("test", 8*3600))
	for _, env := range []*imap.Envelope{nil, {}} {
		m := &imapclient.FetchMessageBuffer{Envelope: env, InternalDate: internal}
		if date := s.summaryFrom(srv.testAccount(), "INBOX", m).Date; date != "2025-12-31T17:02:03Z" {
			t.Errorf("fallback date = %q", date)
		}
	}
}
