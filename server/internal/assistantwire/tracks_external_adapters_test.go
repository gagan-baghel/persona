package assistantwire

import (
	"bytes"
	"encoding/json"
	"testing"
)

// oldDispatchDefaults is TrackDispatchDefaults as builds before the closed policy declared it (#23406): the same JSON,
// with the policy as an optional boolean. Old and new builds run side by side during a rolling upgrade and read each
// other's track configuration.
type oldDispatchDefaults struct {
	Machine               string `json:"machine,omitempty"`
	AllowExternalAdapters *bool  `json:"allow_external_adapters,omitempty"`
}

func strictDecode(t *testing.T, raw []byte, into any) error {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}

func TestExternalAdapterPolicyReadsAndWritesTheOldBoolean(t *testing.T) {
	yes, no := true, false
	for _, c := range []struct {
		old    *bool
		policy ExternalAdapterPolicy
		allows bool
	}{{nil, ExternalAdaptersUnset, true}, {&yes, ExternalAdaptersAllowed, true}, {&no, ExternalAdaptersBlocked, false}} {
		// An older build wrote it; this one reads it.
		oldJSON, err := json.Marshal(oldDispatchDefaults{Machine: "box", AllowExternalAdapters: c.old})
		if err != nil {
			t.Fatal(err)
		}
		var got TrackDispatchDefaults
		if err := strictDecode(t, oldJSON, &got); err != nil || got.ExternalAdapters != c.policy || got.ExternalAdapters.Allows() != c.allows {
			t.Errorf("%s read as %q (allows %t), %v; want %q", oldJSON, got.ExternalAdapters, got.ExternalAdapters.Allows(), err, c.policy)
		}
		// This build writes it: the same bytes, and an older build reads the same answer.
		newJSON, err := json.Marshal(TrackDispatchDefaults{Machine: "box", ExternalAdapters: c.policy})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(newJSON, oldJSON) {
			t.Errorf("%q writes %s, older builds wrote %s", c.policy, newJSON, oldJSON)
		}
		var back oldDispatchDefaults
		if err := strictDecode(t, newJSON, &back); err != nil || (back.AllowExternalAdapters == nil) != (c.old == nil) ||
			(c.old != nil && *back.AllowExternalAdapters != *c.old) {
			t.Errorf("an older build read %s as %v, %v", newJSON, back.AllowExternalAdapters, err)
		}
	}
	// null reads as unset in both; what the boolean refused is refused.
	var got TrackDispatchDefaults
	if err := strictDecode(t, []byte(`{"allow_external_adapters":null}`), &got); err != nil || got.ExternalAdapters != ExternalAdaptersUnset {
		t.Errorf("null: %q %v", got.ExternalAdapters, err)
	}
	for _, bad := range []string{`"true"`, `"allowed"`, `1`, `{}`} {
		raw := []byte(`{"allow_external_adapters":` + bad + `}`)
		var old oldDispatchDefaults
		if strictDecode(t, raw, &old) == nil {
			t.Fatalf("older builds accepted %s", raw)
		}
		if err := strictDecode(t, raw, &TrackDispatchDefaults{}); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	if _, err := json.Marshal(ExternalAdapterPolicy("maybe")); err == nil {
		t.Error("wrote a policy outside the set")
	}
}
