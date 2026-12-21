package extwire

import (
	"encoding/json"
	"testing"
)

func TestUICapabilities(t *testing.T) {
	for _, test := range []struct {
		values []string
		want   UICapabilities
	}{
		{nil, ""}, {[]string{""}, UINone}, {[]string{"none"}, UINone},
		{[]string{"not_web_bundle, web_bundle_next"}, UINone},
		{[]string{"future", " web_bundle , other"}, UIWebBundle},
		{[]string{"web_bundle, none"}, UINone},
	} {
		if got := ParseUICapabilities(test.values); got != test.want {
			t.Errorf("%q: got %q, want %q", test.values, got, test.want)
		}
	}
}

func TestAuthorizedOwnerWire(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reply     string
		verdict   OwnerVerdict
		roundtrip string
	}{
		{"legacy", `{"ok":true}`, OwnerUnreported, `{"ok":true}`},
		{"third party", `{"ok":true,"owner":false}`, OwnerThirdParty, `{"ok":true,"owner":false}`},
		{"owner", `{"ok":true,"owner":true}`, OwnerConfirmed, `{"ok":true,"owner":true}`},
		{"null", `{"ok":true,"owner":null}`, OwnerUnreported, `{"ok":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reply Authorized
			if err := json.Unmarshal([]byte(tc.reply), &reply); err != nil || reply.Owner != tc.verdict {
				t.Fatalf("decode %s: owner %v, want %v (%v)", tc.reply, reply.Owner, tc.verdict, err)
			}
			encoded, err := json.Marshal(reply)
			if err != nil || string(encoded) != tc.roundtrip {
				t.Errorf("encode: %s, want %s (%v)", encoded, tc.roundtrip, err)
			}
		})
	}
	var reply Authorized
	if err := json.Unmarshal([]byte(`{"owner":"true"}`), &reply); err == nil {
		t.Fatal("decoded a string as an owner verdict")
	}
}
