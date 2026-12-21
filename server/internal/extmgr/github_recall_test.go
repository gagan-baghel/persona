//go:build !persona_without_github && !persona_core_only && !persona_without_lark

package extmgr

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/db"
)

// Mail cannot be taken back (a sent mail is out of the connector's hands), and neither can a send an extension recorded
// under the id of a connector that can recall other things (GitHub's, registered here: it is the kind of message that
// is refused, not a connector that is missing): no connector but one that says it can offers a recall.
func TestRecallSentNeverMailsNorRecordedSends(t *testing.T) {
	needsLarkModule(t)
	h := newTestManager(t)
	st := newSentLedgerStore()
	h.store = st
	h.mail = &sendingMail{replyMail: *newReplyMail(t), id: "1A2B.3C4D@hub.example.com"}
	h.connectors = h.newConnectors([]connector.Rule{{Connector: "mail", Action: "mail_send", Decision: connector.Allow}})
	h.registerConnectors()
	if err := h.addConnector(signedInGitHub(t)); err != nil {
		t.Fatal(err)
	}
	if _, ok := connector.RecallerOf(h.connectors.Get("github")); !ok {
		t.Fatal("GitHub is not registered as a connector that can recall")
	}
	if h.connectors.Get("mail") == nil {
		t.Fatal("mail is not registered")
	}
	args := json.RawMessage(`{"account_id":"acc1","to":[{"email":"someone@example.com"}],"subject":"示例","text":"附件已更新"}`)
	if r := h.callConnector(context.Background(), asker{}, "mail_send", args); r.IsError {
		t.Fatalf("send: %+v", r)
	}
	if _, err := st.RecordSentAsUser(context.Background(), db.SentAsUser{At: time.Now(), Connector: "github", Action: sentRecordAction, MessageRef: "5"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentLedgerNow = time.Now })
	for _, tc := range []struct{ connector, why string }{
		{"mail", "cannot take back what it sent"},
		{"github", "cannot take back this kind of message"},
	} {
		var row db.SentAsUser
		for _, r := range st.all() {
			if r.Connector == tc.connector {
				row = r
			}
		}
		if row.ID == 0 || row.MessageRef == "" {
			t.Fatalf("%s: no row with a message ref: %+v", tc.connector, row)
		}
		sentLedgerNow = func() time.Time { return row.At }
		_, err := h.RecallSent(context.Background(), row.ID, func(context.Context, db.SentAsUser) error {
			t.Errorf("%s: the user was asked", row.Connector)
			return nil
		})
		if codeOf(err) != RecallNotRecallable || !strings.Contains(err.Error(), tc.why) {
			t.Errorf("%s %s: %v", row.Connector, row.Action, err)
		}
	}
}
