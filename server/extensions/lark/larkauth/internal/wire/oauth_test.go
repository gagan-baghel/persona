package wire

import (
	"encoding/json"
	"testing"
)

func TestCredentialsAndGrantVocabulary(t *testing.T) {
	var got Credentials
	if err := json.Unmarshal([]byte(`{"access_token":"short","refresh_token":"rotated","expires_in":30,"refresh_token_expires_in":7200,"scope":"read","token_type":"Bearer"}`), &got); err != nil {
		t.Fatal(err)
	}
	if got.AccessToken != "short" || got.RefreshToken != "rotated" || got.ExpiresIn != 30 || got.RefreshExpiresIn != 7200 || got.Scope != "read" {
		t.Fatal("platform credentials lost fields or mixed up lifetimes")
	}
	if !GrantType("refresh_token").Valid() || !GrantType("authorization_code").Valid() || GrantType("client_credentials").Valid() {
		t.Fatal("only user grants may reach the delegated provider")
	}
}

func TestUnknownOutcomesStayDistinct(t *testing.T) {
	if !DeviceStatus("denied").Valid() || !CLIStatus("revoked").Valid() || !ErrorKind("invalid_grant").Valid() || !ConfigureIssue("patch_scope").Valid() {
		t.Fatal("a known refusal was dropped")
	}
	if DeviceStatus("future").Valid() || CLIStatus("future").Valid() || ErrorKind("future").Valid() || ConfigureIssue("future").Valid() {
		t.Fatal("an unknown upstream value became a known outcome")
	}
}
