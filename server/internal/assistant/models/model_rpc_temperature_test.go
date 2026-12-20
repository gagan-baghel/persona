package models

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// TestModelCompleteTemperatureDecoding keeps the optional field distinguishable
// from an omitted one: an explicit 0 must survive as a non-nil pointer so it is
// forwarded rather than replaced by the model default.
func TestModelCompleteTemperatureDecoding(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want *float64
	}{
		{name: "omitted", raw: `{"messages":[{"role":"user","content":"hi"}]}`, want: nil},
		{name: "zero is explicit", raw: `{"messages":[{"role":"user","content":"hi"}],"temperature":0}`, want: floatPtr(0)},
		{name: "fraction", raw: `{"messages":[{"role":"user","content":"hi"}],"temperature":0.7}`, want: floatPtr(0.7)},
		{name: "upper bound", raw: `{"messages":[{"role":"user","content":"hi"}],"temperature":2}`, want: floatPtr(2)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p assistantwire.ModelCompleteParams
			if err := json.Unmarshal([]byte(tc.raw), &p); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if tc.want == nil {
				if p.Temperature != nil {
					t.Fatalf("Temperature = %v, want nil for omitted field", *p.Temperature)
				}
				return
			}
			if p.Temperature == nil || *p.Temperature != *tc.want {
				t.Fatalf("Temperature = %v, want %v", p.Temperature, tc.want)
			}
			checked, err := CheckModelCall(p)
			if err != nil {
				t.Fatalf("CheckModelCall: %v", err)
			}
			if checked.P.Temperature == nil || *checked.P.Temperature != *tc.want {
				t.Fatalf("checked Temperature = %v, want %v", checked.P.Temperature, tc.want)
			}
		})
	}
}

func floatPtr(v float64) *float64 { return &v }

// TestExtensionCompleteTemperatureForwarded proves the optional temperature
// reaches the provider request as ai.Request.Temperature. The ai layer owns the
// protocol range and thinking compatibility, so this test only checks the
// passthrough for a value the Messages protocol accepts.
func TestExtensionCompleteTemperatureForwarded(t *testing.T) {
	s, f, _ := extensionModelService(t, "ok")

	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	f.hello.Models.AI.BaseURL = srv.URL

	for _, temp := range []string{"0.7", "0"} {
		params := `{"messages":[{"role":"user","content":"hi"}],"temperature":` + temp + `}`
		if _, err := completeAs(s, "kb-curator", params); err != nil {
			t.Fatalf("complete temperature=%s: %v", temp, err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 2 {
		t.Fatalf("got %d upstream calls, want 2", len(bodies))
	}
	if got, ok := bodies[0]["temperature"].(float64); !ok || got != 0.7 {
		t.Fatalf("first upstream temperature = %v (%T), want 0.7", bodies[0]["temperature"], bodies[0]["temperature"])
	}
	if got, ok := bodies[1]["temperature"].(float64); !ok || got != 0 {
		t.Fatalf("second upstream temperature = %v (%T), want explicit 0", bodies[1]["temperature"], bodies[1]["temperature"])
	}
}

// TestExtensionCompleteTemperatureOutsideProtocolRangeIsDropped confirms the
// hub does not re-implement range validation: a contract-valid 1.5 (schema
// allows up to 2) is accepted and forwarded to ai, which omits it for the
// Messages protocol whose range is 0..1 rather than sending an invalid value.
func TestExtensionCompleteTemperatureOutsideProtocolRangeIsDropped(t *testing.T) {
	s, f, _ := extensionModelService(t, "ok")

	var mu sync.Mutex
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		_, _ = w.Write([]byte(`{"content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	f.hello.Models.AI.BaseURL = srv.URL

	params := `{"messages":[{"role":"user","content":"hi"}],"temperature":1.5}`
	if _, err := completeAs(s, "kb-curator", params); err != nil {
		t.Fatalf("complete: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("got %d calls, want 1", len(bodies))
	}
	if _, present := bodies[0]["temperature"]; present {
		t.Fatalf("Messages protocol must omit temperature 1.5 (range 0..1), body=%v", bodies[0])
	}
}

// TestCheckModelCallTemperatureRange pins the global contract boundary [0, 2]
// at the hub. Values inside the contract (including the endpoints and 1.5) pass
// and are left to the ai layer's per-protocol rules; non-finite or out-of-range
// values are rejected as invalid_params before anything is resolved or sent.
func TestCheckModelCallTemperatureRange(t *testing.T) {
	params := func(temp *float64) assistantwire.ModelCompleteParams {
		return assistantwire.ModelCompleteParams{
			Messages:    []assistantwire.ModelMessage{{Role: "user", Content: "hi"}},
			Temperature: temp,
		}
	}

	for name, temp := range map[string]*float64{
		"nil":  nil,
		"zero": floatPtr(0),
		"mid":  floatPtr(1.5),
		"max":  floatPtr(2),
	} {
		t.Run("valid/"+name, func(t *testing.T) {
			if _, err := CheckModelCall(params(temp)); err != nil {
				t.Fatalf("CheckModelCall(%s): %v", name, err)
			}
		})
	}

	for name, value := range map[string]float64{
		"negative":     -0.1,
		"above max":    2.5,
		"nan":          math.NaN(),
		"positive inf": math.Inf(1),
		"negative inf": math.Inf(-1),
	} {
		t.Run("invalid/"+name, func(t *testing.T) {
			_, err := CheckModelCall(params(floatPtr(value)))
			if rpcCode(err) != "invalid_params" {
				t.Fatalf("CheckModelCall(%s) err = %v, want invalid_params", name, err)
			}
		})
	}
}
