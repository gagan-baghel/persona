package mail

import (
	"encoding/json"
	"testing"
)

// These bytes come from the legacy API. Keep field order, HTML escaping,
// omitted values and the distinction between a missing flag and false.
func TestLegacyWire(t *testing.T) {
	for _, tc := range []struct {
		name string
		dst  any
		data string
	}{
		{"account", &MailAccount{Password: "private", OAuth: &OAuthCreds{ClientID: "test"}}, `{"id":"acc_001122aabbcc","name":"Home","email":"me@example.com","provider":"imap","auth":"password","username":"me","imap_host":"imap.example.com","imap_port":993,"smtp_host":"smtp.example.com","smtp_port":465,"smtp_security":"tls","status":"future","error":""}`},
		{"add", &AddAccountRequest{}, `{"name":"Home","email":"me@example.com","imap_security":"starttls","smtp_port":587}`},
		{"folder", &Mailbox{}, `{"name":"Work:#/2026","role":"future","unseen":1,"total":2}`},
		{"page", &ListResult{}, `{"messages":[{"account_id":"acc_001122aabbcc","mailbox":"INBOX","uid":4294967295,"message_id":"\u003cm@example.com\u003e","subject":"Plan","from":{"name":"","email":"me@example.com"},"to":[],"date":"2006-01-02T22:04:05Z","snippet":"","seen":false,"answered":true,"flagged":false,"has_attachments":false}],"has_more":true,"next_before_uid":4294967295,"uid_validity":42,"headers_only":true}`},
		{"merged", &ListResult{}, `{"messages":[],"has_more":false}`},
		{"flags", &SetFlagsRequest{}, `{"mailbox":"INBOX","seen":false}`},
		{"move by role", &MoveRequest{}, `{"mailbox":"INBOX","uid_validity":4294967295,"to":"archive"}`},
		{"batch by name", &BatchMoveRequest{}, `{"mailbox":"INBOX","uid_validity":8,"to_mailbox":"Work:#/2026","uids":[9,7,9]}`},
		{"result", &BatchMoveItem{}, `{"uid":9,"status":"future","dest_uid":11,"dest_uid_validity":23}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(tc.data), tc.dst); err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(tc.dst)
			if err != nil || string(got) != tc.data {
				t.Fatalf("encoded %s, %v, want %s", got, err, tc.data)
			}
		})
	}
}

func TestLegacySendReferences(t *testing.T) {
	const start = `{"account_id":"acc_1","to":[{"name":"","email":"me@example.com"}],"subject":"Re: plan","text":"OK","in_reply_to":"p2","references":`
	const want = start + `"\u003cp1\u003e p2"}`
	for _, refs := range []string{`["<p1>","p2"]`, `"<p1> p2"`} {
		var req SendRequest
		if err := json.Unmarshal([]byte(start+refs+"}"), &req); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(req)
		if err != nil || string(got) != want {
			t.Fatalf("references %s encoded as %s, %v, want %s", refs, got, err, want)
		}
	}
	var ids MessageIDs
	if err := json.Unmarshal([]byte(`["p1",2]`), &ids); err == nil || err.Error() != "references must be a string or an array of strings" {
		t.Fatalf("mixed references error = %v", err)
	}
}
