package mail

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestLegacyTransferAndPublicAccount(t *testing.T) {
	for _, tc := range []struct{ wire, secret string }{
		{`{"id":" a ","email":" me@example.com ","auth":"password","password":"fixture-password","error":"old manager"}`, "fixture-password"},
		{`{"id":" a ","email":" me@example.com ","auth":"oauth2","oauth":{"client_id":"client","refresh_token":"fixture-refresh"}}`, "fixture-refresh"},
	} {
		a, err := DecodeTransfer([]byte(tc.wire))
		if err != nil || a.ID != "a" || a.Email != "me@example.com" || a.Status != MailAccountStatusOK || a.Error != "" {
			t.Fatal("invalid identity or health after import")
		}
		a.Error = "old manager"
		wire, err := EncodeTransfer(*a)
		if err != nil || !bytes.Contains(wire, []byte(tc.secret)) || bytes.Contains(wire, []byte(a.Error)) {
			t.Fatal("lost credential or transferred local health")
		}
		public, err := json.Marshal(a)
		if err != nil || bytes.Contains(public, []byte(tc.secret)) {
			t.Fatal("credential escaped into public JSON")
		}
	}
	_, err := DecodeTransfer([]byte(`{"password":"fixture-password", "oauth":false}`))
	if err == nil || strings.Contains(err.Error(), "fixture-password") {
		t.Fatal("unsafe import error")
	}
}
