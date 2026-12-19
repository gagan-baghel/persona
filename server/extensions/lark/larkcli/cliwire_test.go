package larkcli

import (
	"strings"
	"testing"
)

func TestResponseDecoding(t *testing.T) {
	var reply struct{ Value int }
	for _, raw := range []string{`{"data":{"Value":7}}`, `{"data":null,"Value":7}`, `{"Value":7}`} {
		reply.Value = 0
		if err := DecodeData([]byte(raw), &reply); err != nil || reply.Value != 7 {
			t.Fatalf("decode %s = %+v, %v", raw, reply, err)
		}
	}
	if err := DecodeData([]byte(`{"data":`), &reply); err == nil {
		t.Fatal("accepted truncated JSON")
	}
	if v := parseVersion("lark-cli version 1.12.3-beta"); v != "1.12.3-beta" || CompareVersion(v, "1.2.4") <= 0 {
		t.Fatalf("version = %q", v)
	}
}

func TestClassifyFailure(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		want   string
		scopes string
	}{
		{`{"error":{"type":"validation","message":"not logged in, token expired"}}`, kindOther, ""},
		{`{"error":{"type":"validation","code":"1020"}}`, kindStalePageToken, ""},
		{`{"error":{"type":"permission","message":"Missing required scope(s): a, b, a"}}`, kindMissingPermission, "a,b"},
		{`{"error":{"type":"authentication","subtype":"token_expired"}}`, kindExpired, ""},
		{`{"code":230002}`, kindBotNotInChat, ""},
	} {
		got, scopes := ClassifyFailure(Captured(nil, []byte(tc.raw)), true)
		if got.String() != tc.want || !got.Valid() || strings.Join(scopes, ",") != tc.scopes {
			t.Errorf("got %q %q for %s", got.String(), scopes, tc.raw)
		}
	}
}
