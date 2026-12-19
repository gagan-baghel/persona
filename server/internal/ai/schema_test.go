package ai

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const fixtureSchema = `{"type":"object","properties":{"answer":{"type":"string","enum":["yes","no"]}},"required":["answer"],"additionalProperties":false}`

// schemaRequest is shortRequest with an answer schema.
func schemaRequest() Request {
	r := shortRequest(false)
	r.Schema = NewSchema("fixture_answer", json.RawMessage(fixtureSchema))
	return r
}

// captureBodies is a transport that keeps each request's JSON body and answers with respond(call) (nil: a stream
// that says "ok").
func captureBodies(t *testing.T, api string, bodies *[]map[string]any, respond func(call int) *http.Response) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		*bodies = append(*bodies, body)
		if respond != nil {
			if resp := respond(len(*bodies)); resp != nil {
				resp.Request = req
				return resp, nil
			}
		}
		return okStreamResponse(req, api), nil
	})
}

func badRequest(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

// A request's Schema goes out as each protocol's strict structured output: the Responses API's text.format and Chat
// Completions' response_format, both a strict json_schema with the schema as given. The Messages and Gemini protocols
// are sent nothing new (their answer follows the prompt), and a request without a Schema sends neither field.
func TestASchemaIsSentAsTheProtocolsStructuredOutput(t *testing.T) {
	var schema any
	if err := json.Unmarshal([]byte(fixtureSchema), &schema); err != nil {
		t.Fatal(err)
	}
	strictFormat := map[string]any{"type": "json_schema", "name": "fixture_answer", "schema": schema, "strict": true}
	for _, tc := range []struct {
		api, field string
		want       any
	}{
		{"responses", "text", map[string]any{"format": strictFormat}},
		{"chat", "response_format", map[string]any{"type": "json_schema",
			"json_schema": map[string]any{"name": "fixture_answer", "schema": schema, "strict": true}}},
		{"messages", "", nil},
		{"gemini", "", nil},
	} {
		t.Run(tc.api, func(t *testing.T) {
			var bodies []map[string]any
			client := NewWith(Config{API: tc.api, BaseURL: "https://gateway.example/v1", APIKey: "fixture-key", Model: "fixture-model"},
				captureBodies(t, tc.api, &bodies, nil))
			reply, _ := client.Chat(t.Context(), schemaRequest())
			_, _ = client.Chat(t.Context(), shortRequest(false))
			if len(bodies) != 2 {
				t.Fatalf("%d requests, want 2", len(bodies))
			}
			if tc.field != "" && !reflect.DeepEqual(bodies[0][tc.field], tc.want) {
				t.Errorf("%s = %#v, want %#v", tc.field, bodies[0][tc.field], tc.want)
			}
			for i, body := range bodies {
				for _, field := range []string{"text", "response_format", "output_config", "output_format"} {
					if _, sent := body[field]; sent && (i == 1 || field != tc.field) {
						t.Errorf("request %d sent %s: %#v", i+1, field, body[field])
					}
				}
				if config := fmtJSON(body["generationConfig"]); strings.Contains(config, "chema") || strings.Contains(config, "MimeType") {
					t.Errorf("request %d asked Gemini for a schema: %s", i+1, config)
				}
			}
			if reply.Unstructured {
				t.Errorf("reply = %+v: unstructured though nothing refused the schema", reply)
			}
		})
	}
}

func fmtJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// An upstream that refuses the structured output parameter (a 400 naming it) is asked once more without it, and the
// reply says the answer followed the prompt alone (Unstructured); a second refusal is final. A 400 that names the
// parameter but carries a recognized machine code (here: the model is unknown) is not retried, and neither is any
// other 400.
func TestARefusedSchemaIsAskedForOnceMoreWithoutIt(t *testing.T) {
	const (
		responsesRefusal = `{"error":{"message":"Unsupported parameter: 'text.format' is not supported with this model.","type":"invalid_request_error","param":"text.format","code":"unsupported_parameter"}}`
		chatRefusal      = `{"error":{"message":"response_format json_schema is not supported by this model","type":"invalid_request_error"}}`
		recognized       = `{"error":{"message":"The model does not exist or does not take response_format","code":"model_not_found"}}`
		other            = `{"error":{"message":"messages: at least one message is required","type":"invalid_request_error"}}`
	)
	for _, tc := range []struct {
		name, api, field, refusal string
		always                    bool
		wantCalls                 int
		wantErr                   bool
	}{
		{"responses refusal", "responses", "text", responsesRefusal, false, 2, false},
		{"responses refuses twice", "responses", "text", responsesRefusal, true, 2, true},
		{"chat refusal", "chat", "response_format", chatRefusal, false, 2, false},
		{"chat refuses twice", "chat", "response_format", chatRefusal, true, 2, true},
		{"responses recognized code", "responses", "text", recognized, false, 1, true},
		{"chat recognized code", "chat", "response_format", recognized, false, 1, true},
		{"responses other 400", "responses", "text", other, false, 1, true},
		{"chat other 400", "chat", "response_format", other, false, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bodies []map[string]any
			client := NewWith(Config{API: tc.api, BaseURL: "https://gateway.example/v1", APIKey: "fixture-key", Model: "fixture-model"},
				captureBodies(t, tc.api, &bodies, func(call int) *http.Response {
					if call == 1 || tc.always {
						return badRequest(tc.refusal)
					}
					return nil
				}))
			reply, err := client.Chat(t.Context(), schemaRequest())
			if len(bodies) != tc.wantCalls || (err != nil) != tc.wantErr {
				t.Fatalf("%d calls, err %v; want %d calls (error %v)", len(bodies), err, tc.wantCalls, tc.wantErr)
			}
			if _, sent := bodies[0][tc.field]; !sent {
				t.Errorf("the first call had no %s", tc.field)
			}
			if tc.wantCalls == 2 {
				if _, sent := bodies[1][tc.field]; sent {
					t.Errorf("the second call still sent %s", tc.field)
				}
			}
			if !tc.wantErr && (reply.Text != "ok" || !reply.Unstructured) {
				t.Errorf("reply = %+v, want ok and unstructured", reply)
			}
		})
	}
}
