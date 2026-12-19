package assistantwire

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestModelCandidateEffortWire(t *testing.T) {
	want := []wire.ModelEffort{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	if !slices.Equal(wire.ModelEfforts, want) {
		t.Fatalf("unexpected effort vocabulary %v", wire.ModelEfforts)
	}
	for _, level := range want {
		in := wire.ModelCompleteParams{
			Messages:   []wire.ModelMessage{{Role: wire.ModelRoleUser, Content: "hello"}},
			Candidates: []wire.ModelCandidate{{Model: "first", Effort: level}, {Model: "second"}},
		}
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := wire.ValidateJSON("ModelCompleteParams", raw); err != nil {
			t.Fatal(err)
		}
		var p ModelCompleteParams
		if err := json.Unmarshal(raw, &p); err != nil || len(p.Candidates) != 2 || p.Candidates[0].Effort != level || p.Candidates[1].Effort != "" || p.Models != nil {
			t.Fatalf("assistant decoded %s as %+v: %v", raw, p, err)
		}
		if got, err := json.Marshal(p); err != nil || string(got) != string(raw) {
			t.Fatalf("round trip changed %s to %s: %v", raw, got, err)
		}
		out := ModelCompleteResult{Text: "ok", Model: "second", StopReason: "end_turn", Candidate: "second", Effort: level,
			Attempts: []ModelAttempt{{Model: "first", Effort: "off", Code: "model_failed", Message: "empty"}}}
		reply, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := wire.ValidateJSON("ModelCompleteResult", reply); err != nil {
			t.Fatal(err)
		}
		var sdk wire.ModelCompleteResult
		if err := json.Unmarshal(reply, &sdk); err != nil || sdk.Effort != level || len(sdk.Attempts) != 1 || sdk.Attempts[0].Effort != "off" {
			t.Fatalf("SDK decoded %s as %+v: %v", reply, sdk, err)
		}
	}
}

func TestModelCandidateEffortSchemaRejectsInvalidForms(t *testing.T) {
	for _, fields := range []string{
		`"models":["a"],"candidates":[{"model":"b"}]`,
		`"candidates":null`, `"candidates":[]`, `"candidates":[{}]`,
		`"candidates":[{"model":"a","effort":null}]`,
		`"candidates":[{"model":"a","effort":""}]`,
		`"candidates":[{"model":"a","effort":"none"}]`,
		`"candidates":[{"model":"a","extra":true}]`,
	} {
		raw := []byte(`{"messages":[{"role":"user","content":"hello"}],` + fields + `}`)
		if wire.ValidateJSON("ModelCompleteParams", raw) == nil {
			t.Errorf("schema accepted %s", raw)
		}
	}
}

func TestModelCandidateEffortLegacyBytes(t *testing.T) {
	const legacy = `{"text":"ok","model":"b","stop_reason":"end_turn","usage":{"input_tokens":0,"output_tokens":0,"requests":0},"candidate":"b","attempts":[{"model":"a","code":"model_failed","message":"empty","seconds":1,"usage":{"input_tokens":0,"output_tokens":0,"requests":0}}]}`
	for _, result := range []any{new(ModelCompleteResult), new(wire.ModelCompleteResult)} {
		if err := json.Unmarshal([]byte(legacy), result); err != nil {
			t.Fatal(err)
		}
		if got, err := json.Marshal(result); err != nil || string(got) != legacy {
			t.Fatalf("%T changed legacy bytes to %s: %v", result, got, err)
		}
	}
}

func TestModelCacheSystemWire(t *testing.T) {
	const base = `"messages":[{"role":"user","content":"hello"}]`
	for _, enabled := range []bool{false, true} {
		sdk := wire.ModelCompleteParams{CacheSystem: enabled, Messages: []wire.ModelMessage{{Role: wire.ModelRoleUser, Content: "hello"}}}
		raw, err := json.Marshal(sdk)
		if err != nil {
			t.Fatal(err)
		}
		if err := wire.ValidateJSON("ModelCompleteParams", raw); err != nil {
			t.Fatal(err)
		}
		var p ModelCompleteParams
		if err := json.Unmarshal(raw, &p); err != nil || p.CacheSystem != enabled {
			t.Fatalf("%s: %+v %v", raw, p, err)
		}
		if got, err := json.Marshal(p); err != nil || string(got) != string(raw) || (!enabled && string(got) != "{"+base+"}") {
			t.Fatalf("round trip %s -> %s: %v", raw, got, err)
		}
	}
	for _, field := range []string{`"cache_system":"true"`, `"cache_system":null`, `"cache_systems":true`} {
		raw := []byte("{" + base + "," + field + "}")
		if wire.ValidateJSON("ModelCompleteParams", raw) == nil || json.Unmarshal(raw, new(ModelCompleteParams)) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
