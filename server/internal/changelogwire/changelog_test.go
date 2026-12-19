package changelogwire_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/changelogwire"
)

func TestChangelogSummaryChangeKindWire(t *testing.T) {
	for _, tc := range []struct {
		wire string
		kind changelogwire.ChangeKind
	}{
		{`"feature"`, changelogwire.Feature},
		{`"fix"`, changelogwire.Fix},
		{`"performance"`, changelogwire.Performance},
		{`"improvement"`, changelogwire.Improvement},
		{`"future_kind"`, changelogwire.UnknownKind},
	} {
		var change assistantwire.ChangelogSummaryChange
		if err := json.Unmarshal([]byte(`{"kind":`+tc.wire+`}`), &change); err != nil || change.Kind != tc.kind {
			t.Fatalf("decode %s: kind=%q err=%v", tc.wire, change.Kind, err)
		}
		if tc.kind.Valid() {
			raw, err := json.Marshal(change.Kind)
			if err != nil || string(raw) != tc.wire {
				t.Fatalf("encode %q: JSON=%q err=%v", change.Kind, raw, err)
			}
		}
	}
}

func TestChangelogSettingStateWire(t *testing.T) {
	for _, tc := range []struct {
		state changelogwire.SettingState
		wire  string // empty means the field is absent
	}{
		{changelogwire.SettingStateUnset, ""},
		{changelogwire.SettingStateDisabled, "false"},
		{changelogwire.SettingStateEnabled, "true"},
	} {
		for _, reply := range []any{
			changelogwire.TryIt{Enabled: tc.state},
			assistantwire.ChangelogSummarySetting{Enabled: tc.state},
		} {
			raw, err := json.Marshal(reply)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil || string(fields["enabled"]) != tc.wire {
				t.Fatalf("encode %T: JSON=%s err=%v, want enabled=%q", reply, raw, err, tc.wire)
			}
			var decoded changelogwire.TryIt
			if err := json.Unmarshal(raw, &decoded); err != nil || decoded.Enabled != tc.state {
				t.Fatalf("decode %s: state=%v err=%v, want %v", raw, decoded.Enabled, err, tc.state)
			}
		}
	}
}

func TestChangelogSettingStateNullAndInvalidJSON(t *testing.T) {
	state := changelogwire.SettingStateEnabled
	if err := json.Unmarshal([]byte("null"), &state); err != nil || state != changelogwire.SettingStateUnset {
		t.Fatalf("decode null: state=%v err=%v", state, err)
	}
	for _, raw := range []string{`"false"`, `0`} {
		if err := json.Unmarshal([]byte(raw), &state); err == nil {
			t.Errorf("accepted %s as a Boolean setting state", raw)
		}
	}
}
