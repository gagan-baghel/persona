package hub

import (
	"maps"
	"net/url"
	"reflect"
	"testing"
)

func TestPeerCodeBrandAliasesPreserveThePairingInputs(t *testing.T) {
	values := url.Values{"hub": {"fixture-hub"}, "name": {"Example hub"}, "fp": {"fixture-pin"}, "tls": {"18662"},
		"code": {"jx_fixture"}, "url": {"https://hub.example.com:18662", "https://[2001:db8::1]:18662"}}
	old, err := parsePeerCode("persona://peer?" + values.Encode())
	meshNoError(t, err)
	current, err := parsePeerCode(" persona://peer?" + values.Encode() + "\n")
	if err != nil || !reflect.DeepEqual(current, old) {
		t.Fatalf("alias changed pairing inputs: %+v %v", current, err)
	}
	for _, key := range []string{"hub", "fp", "code", "url"} {
		incomplete := maps.Clone(values)
		incomplete.Del(key)
		if _, err := parsePeerCode("persona://peer?" + incomplete.Encode()); err == nil {
			t.Errorf("missing %s accepted", key)
		}
	}
	for _, raw := range []string{"other://peer?" + values.Encode(), "persona://pair?" + values.Encode(), "persona://peer?%zz"} {
		if _, err := parsePeerCode(raw); err == nil {
			t.Errorf("invalid code accepted: %s", raw)
		}
	}
}
