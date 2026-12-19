package nodecua

import (
	"encoding/json"
	"testing"
)

func TestMCPMessageParamsJSONRoundTrip(t *testing.T) {
	id := int64(7)
	params := `{"name":"js","arguments":{"code":"return 1"},"_meta":{"x-codex-turn-metadata":{"session_id":"session-1","turn_id":"turn-1"}}}`
	msg := mcpMessage{JSONRPC: "2.0", ID: &id, Method: "tools/call", Params: mcpParams(params)}
	wire, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":` + params + `}`
	if string(wire) != want {
		t.Fatalf("wire = %s, want %s", wire, want)
	}
	var decoded mcpMessage
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if string(decoded.Params) != params {
		t.Fatalf("params = %s, want %s", decoded.Params, params)
	}
	if decoded.Result != nil {
		t.Fatalf("unexpected result: %s", decoded.Result)
	}
}

func TestMCPMessageResultJSONRoundTrip(t *testing.T) {
	id := int64(7)
	result := `{"content":[{"type":"text","text":"{\"ok\":true}"},{"type":"image","data":"AAAA","mimeType":"image/png"}],"isError":false}`
	msg := mcpMessage{JSONRPC: "2.0", ID: &id, Result: mcpResult(result)}
	wire, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"jsonrpc":"2.0","id":7,"result":` + result + `}`
	if string(wire) != want {
		t.Fatalf("wire = %s, want %s", wire, want)
	}
	var decoded mcpMessage
	if err := json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if string(decoded.Result) != result {
		t.Fatalf("result = %s, want %s", decoded.Result, result)
	}
	if decoded.Params != nil {
		t.Fatalf("unexpected params: %s", decoded.Params)
	}
}

func TestMCPMessagePayloadOmissionNullAndEmptyObject(t *testing.T) {
	tests := []struct {
		name       string
		params     mcpParams
		result     mcpResult
		want       string
		wantParams mcpParams
		wantResult mcpResult
	}{
		{name: "nil payloads are omitted", want: `{"jsonrpc":"2.0"}`},
		{name: "empty payloads are omitted", params: mcpParams{}, result: mcpResult{}, want: `{"jsonrpc":"2.0"}`},
		{
			name: "explicit null is retained", params: mcpParams("null"), result: mcpResult("null"),
			want: `{"jsonrpc":"2.0","params":null,"result":null}`, wantParams: mcpParams("null"), wantResult: mcpResult("null"),
		},
		{
			name: "empty objects are retained", params: mcpParams(`{}`), result: mcpResult(`{}`),
			want: `{"jsonrpc":"2.0","params":{},"result":{}}`, wantParams: mcpParams(`{}`), wantResult: mcpResult(`{}`),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			wire, err := json.Marshal(mcpMessage{JSONRPC: "2.0", Params: tc.params, Result: tc.result})
			if err != nil {
				t.Fatal(err)
			}
			if string(wire) != tc.want {
				t.Fatalf("wire = %s, want %s", wire, tc.want)
			}
			var decoded mcpMessage
			if err := json.Unmarshal(wire, &decoded); err != nil {
				t.Fatal(err)
			}
			if string(decoded.Params) != string(tc.wantParams) || string(decoded.Result) != string(tc.wantResult) {
				t.Fatalf("round trip = params %s, result %s; want params %s, result %s", decoded.Params, decoded.Result, tc.wantParams, tc.wantResult)
			}
		})
	}
}
