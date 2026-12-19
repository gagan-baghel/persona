package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestCacheKeepaliveCloudCodeDefaultsAndCompatibility(t *testing.T) {
	enabled := true
	p := NewCacheKeepalive(&enabled, nil, nil, CloudCodeKeepalive{})
	if !p.Valid() || p.CloudCode.Enabled || p.IntervalMinutes != 55 || p.MaxRequests != 24 {
		t.Fatalf("legacy defaults changed: %+v", p)
	}
	body, err := json.Marshal(p)
	if err != nil || string(body) != `{"enabled":true,"interval_minutes":55,"max_requests":24}` {
		t.Fatalf("legacy wire changed: %s %v", body, err)
	}
	var decoded CacheKeepalive
	if err = json.Unmarshal([]byte(`{"enabled":true,"interval_minutes":55,"max_requests":24,"cloud_code":{"enabled":true,"fast_interval_minutes":4,"interval_minutes":48,"min_context_tokens":70000}}`), &decoded); err != nil || !decoded.Valid() || !decoded.CloudCode.Enabled {
		t.Fatalf("new policy rejected: %+v %v", decoded, err)
	}
	for _, v := range []CloudCodeKeepalive{{FastIntervalMinutes: -1}, {IntervalMinutes: 56}, {MinContextTokens: -1}, {MinContextTokens: 10000001}} {
		if v.Valid() {
			t.Fatalf("invalid policy accepted: %+v", v)
		}
	}
}
