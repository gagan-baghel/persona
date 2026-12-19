package mailwire

import (
	"encoding/json"
	"reflect"
	"testing"
)

// These assignments lock the wire fields to their distinct named types at compile time.
var (
	_ MailAccountID     = (MailAccount{}).ID
	_ MailAccountID     = (MailSummary{}).AccountID
	_ MailAccountID     = (ListOptions{}).AccountID
	_ MailAccountID     = (SendRequest{}).AccountID
	_ MailMessageID     = (MailSummary{}).MessageID
	_ MailAttachmentID  = (Attachment{}).ID
	_ OAuthClientID     = (OAuthCreds{}).ClientID
	_ MailAccountStatus = (MailAccount{}).Status
	_ MailboxRole       = (Mailbox{}).Role
	_ BatchMoveStatus   = (BatchMoveItem{}).Status

	_ interface{ String() string } = MailAccountID("")
	_ interface{ String() string } = MailMessageID("")
	_ interface{ String() string } = MailAttachmentID("")
	_ interface{ String() string } = OAuthClientID("")

	// Neighboring compatibility-sensitive fields deliberately keep their old types.
	_ string = (MailAccount{}).Error
	_ *bool  = (SetFlagsRequest{}).Seen
	_ *bool  = (SetFlagsRequest{}).Flagged
)

func TestWireFieldNamedTypes(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{"MailAccountID", MailAccountID("")},
		{"MailMessageID", MailMessageID("")},
		{"MailAttachmentID", MailAttachmentID("")},
		{"OAuthClientID", OAuthClientID("")},
		{"MailAccountStatus", MailAccountStatus("")},
		{"MailboxRole", MailboxRole("")},
		{"BatchMoveStatus", BatchMoveStatus("")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typ := reflect.TypeOf(tt.value)
			if typ.Kind() != reflect.String || typ.Name() != tt.name {
				t.Fatalf("type = %v (kind %v), want distinct string type %s", typ, typ.Kind(), tt.name)
			}
		})
	}
}

func TestTypedWireFieldsJSONRoundTrip(t *testing.T) {
	roundTrip(t, MailAccount{
		ID: "account-1", Name: "Personal", Email: "me@example.com", Provider: ProviderIMAP,
		Auth: AuthPassword, Username: "me@example.com", IMAPHost: "imap.example.com", IMAPPort: 993,
		SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPSecurity: "tls", Status: MailAccountStatusOK,
	})
	roundTrip(t, OAuthCreds{Provider: "google", ClientID: "client-1", RefreshToken: "refresh-1"})
	roundTrip(t, Mailbox{Name: "INBOX", Role: RoleInbox, Unseen: 2, Total: 3})
	roundTrip(t, MailSummary{
		AccountID: "account-1", Mailbox: "INBOX", UID: 42, MessageID: "<message-1@example.com>",
		Subject: "Hello", From: Address{Name: "Sender", Email: "sender@example.com"},
		To: []Address{{Email: "me@example.com"}}, Date: "2026-12-01T00:00:00Z", Snippet: "Hello",
		Seen: true, Answered: true, Flagged: true, HasAttach: true,
	})
	roundTrip(t, Attachment{ID: "attachment-1", Filename: "note.txt", Mime: "text/plain", Size: 12})
	roundTrip(t, ListOptions{AccountID: "account-1", Mailbox: "INBOX", Limit: 20, BeforeUID: 42, Query: "hello"})
	roundTrip(t, SendRequest{
		AccountID: "account-1", To: []Address{{Email: "recipient@example.com"}}, Subject: "Hello",
		Text: "Body", References: MessageIDs("<message-0@example.com>"),
	})
	roundTrip(t, BatchMoveRequest{
		MoveRequest: MoveRequest{Mailbox: "INBOX", UIDValidity: 2, To: string(RoleArchive)},
		UIDs:        []uint32{7, 9},
	})
	roundTrip(t, BatchMoveResult{
		Mailbox: "Archive", Total: 2, Moved: 1, Missing: 1,
		Results: []BatchMoveItem{
			{UID: 7, Status: BatchMoveMoved, DestUID: 11, DestUIDValidity: 3},
			{UID: 9, Status: BatchMoveMissing},
		},
	})
}

func TestUnknownStatusAndRoleAreLossless(t *testing.T) {
	const unknownStatus = "future-account-status"
	var account MailAccount
	if err := json.Unmarshal([]byte(`{"status":"`+unknownStatus+`"}`), &account); err != nil {
		t.Fatalf("unmarshal unknown status: %v", err)
	}
	if account.Status != MailAccountStatus(unknownStatus) {
		t.Fatalf("status = %q, want %q", account.Status, unknownStatus)
	}
	if account.Status.Valid() {
		t.Fatal("unknown status unexpectedly reported valid")
	}
	encoded := roundTrip(t, account)
	assertJSONField(t, encoded, "status", `"`+unknownStatus+`"`)

	const unknownRole = "future-mailbox-role"
	var mailbox Mailbox
	if err := json.Unmarshal([]byte(`{"role":"`+unknownRole+`"}`), &mailbox); err != nil {
		t.Fatalf("unmarshal unknown role: %v", err)
	}
	if mailbox.Role != MailboxRole(unknownRole) {
		t.Fatalf("role = %q, want %q", mailbox.Role, unknownRole)
	}
	if mailbox.Role.Valid() {
		t.Fatal("unknown role unexpectedly reported valid")
	}
	encoded = roundTrip(t, mailbox)
	assertJSONField(t, encoded, "role", `"`+unknownRole+`"`)
}

func TestKnownStatusAndRoleValues(t *testing.T) {
	for _, status := range []MailAccountStatus{MailAccountStatusOK, MailAccountStatusError} {
		if !status.Valid() {
			t.Errorf("known status %q is invalid", status)
		}
	}
	for _, role := range []MailboxRole{RoleInbox, RoleSent, RoleDrafts, RoleTrash, RoleArchive, RoleJunk} {
		if !role.Valid() {
			t.Errorf("known role %q is invalid", role)
		}
	}
	for _, status := range []BatchMoveStatus{
		BatchMoveMoved, BatchMoveMissing, BatchMoveFailed, BatchMovePartial, BatchMoveUnknown, BatchMoveSkipped,
	} {
		if !status.Valid() {
			t.Errorf("known batch move status %q is invalid", status)
		}
	}
	if BatchMoveStatus("future-batch-status").Valid() {
		t.Error("unknown batch move status unexpectedly reported valid")
	}
}

func TestZeroValueJSONAndOmitEmptyCompatibility(t *testing.T) {
	tests := []struct {
		name  string
		value any
		want  string
	}{
		{"MailAccount", MailAccount{}, `{"id":"","name":"","email":"","provider":"","auth":"","username":"","imap_host":"","imap_port":0,"smtp_host":"","smtp_port":0,"smtp_security":"","status":"","error":""}`},
		{"OAuthCreds", OAuthCreds{}, `{"client_id":"","refresh_token":""}`},
		{"Mailbox", Mailbox{}, `{"name":"","role":"","unseen":0,"total":0}`},
		{"MailSummary", MailSummary{}, `{"account_id":"","mailbox":"","uid":0,"message_id":"","subject":"","from":{"name":"","email":""},"to":null,"date":"","snippet":"","seen":false,"answered":false,"flagged":false,"has_attachments":false}`},
		{"Attachment", Attachment{}, `{"id":"","filename":"","mime":"","size":0}`},
		{"ListOptions", ListOptions{}, `{"AccountID":"","Mailbox":"","Limit":0,"BeforeUID":0,"Query":""}`},
		{"SendRequest", SendRequest{}, `{"account_id":"","to":null,"subject":"","text":""}`},
		{"SetFlagsRequest", SetFlagsRequest{}, `{"mailbox":""}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(got) != tt.want {
				t.Fatalf("JSON = %s, want %s", got, tt.want)
			}
		})
	}
}

func roundTrip[T any](t *testing.T, in T) []byte {
	t.Helper()
	encoded, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal %T: %v", in, err)
	}
	var out T
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal %T: %v", in, err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Fatalf("round trip %T = %#v, want %#v; JSON %s", in, out, in, encoded)
	}
	return encoded
}

func assertJSONField(t *testing.T, encoded []byte, field, want string) {
	t.Helper()
	var object map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &object); err != nil {
		t.Fatalf("unmarshal JSON object: %v", err)
	}
	if got := string(object[field]); got != want {
		t.Fatalf("JSON field %s = %s, want %s", field, got, want)
	}
}

func TestMoveOutcomeMarshalJSON(t *testing.T) {
	single, err := json.Marshal(MoveOutcome{Single: &MoveResult{Mailbox: "Archive", UID: 8, UIDValidity: 3}})
	if err != nil || string(single) != `{"mailbox":"Archive","uid":8,"uid_validity":3}` {
		t.Fatalf("single MoveOutcome = %s (%v)", single, err)
	}
	batch, err := json.Marshal(MoveOutcome{Batch: &BatchMoveResult{
		Mailbox: "Archive", Total: 1, Moved: 1,
		Results: []BatchMoveItem{{UID: 7, Status: BatchMoveMoved, DestUID: 8, DestUIDValidity: 3}},
	}})
	if err != nil || string(batch) != `{"mailbox":"Archive","total":1,"moved":1,"missing":0,"failed":0,"partial":0,"unknown":0,"skipped":0,"results":[{"uid":7,"status":"moved","dest_uid":8,"dest_uid_validity":3}]}` {
		t.Fatalf("batch MoveOutcome = %s (%v)", batch, err)
	}
	for _, bad := range []MoveOutcome{
		{},
		{Single: &MoveResult{Mailbox: "Archive"}, Batch: &BatchMoveResult{Mailbox: "Archive", Results: []BatchMoveItem{}}},
	} {
		if got, err := json.Marshal(bad); err == nil {
			t.Fatalf("invalid MoveOutcome %+v marshaled as %s", bad, got)
		}
	}
}
