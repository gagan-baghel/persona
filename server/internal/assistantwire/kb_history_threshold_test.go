package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestHistoryVerySlowMS(t *testing.T) {
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"-1", false}, {"0", true}, {"1", true}, {"60000", true}, {"60001", false}, {"1.5", false}, {"9223372036854775807", false},
	} {
		var cfg KBHistory
		err := json.Unmarshal([]byte(`{"sources":{"example":{"very_slow_ms":`+tc.value+`}}}`), &cfg)
		if (err == nil) != tc.valid {
			t.Errorf("very_slow_ms=%s: %v", tc.value, err)
		}
	}
}

func TestHistorySlowFloorMS(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   int64
	}{
		{`{}`, 0}, {`{"slow_floor_ms":0}`, 0}, {`{"slow_floor_ms":1}`, 1},
		{`{"slow_floor_ms":60000,"very_slow_ms":0}`, 60000},
		{`{"slow_floor_ms":3000,"very_slow_ms":3000}`, 3000},
		{`{"slow_floor_ms":-1}`, -1}, {`{"slow_floor_ms":60001}`, -1},
		{`{"slow_floor_ms":3001,"very_slow_ms":3000}`, -1},
	} {
		var cfg KBHistory
		err := json.Unmarshal([]byte(`{"sources":{"example":`+tc.source+`}}`), &cfg)
		if tc.want < 0 {
			if err == nil {
				t.Errorf("accepted %s", tc.source)
			}
		} else if err != nil || len(cfg.Sources) != 1 || cfg.Sources[0].SlowFloorMS != tc.want {
			t.Errorf("%s: %+v, %v", tc.source, cfg.Sources, err)
		}
	}
}
