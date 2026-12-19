package transcript

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestShareSanitizerRedactsEscapedQuoteAssignments(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		secrets []string
		want    string
	}{
		{
			name:    "escaped_json_curl_payload",
			input:   `curl -d "{\"api_key\":\"synthetic-api-key\",\"password\":\"synthetic-password\",\"user\":\"alice\"}" https://api.example.test`,
			secrets: []string{"synthetic-api-key", "synthetic-password"},
			want:    `curl -d "{\"api_key\":\"[REDACTED]\",\"password\":\"[REDACTED]\",\"user\":\"alice\"}" https://api.example.test`,
		},
		{
			name:    "escaped_json_headers_and_tokens",
			input:   `{\"Authorization\":\"Basic dXNlcjpzeW50aGV0aWM=\",\"access_token\":\"synthetic-access-token\",\"client_secret\":\"synthetic-client-secret\"}`,
			secrets: []string{"dXNlcjpzeW50aGV0aWM=", "synthetic-access-token", "synthetic-client-secret"},
			want:    `{\"Authorization\":\"[REDACTED]\",\"access_token\":\"[REDACTED]\",\"client_secret\":\"[REDACTED]\"}`,
		},
		{
			name:    "escaped_single_quotes",
			input:   `{\'token\':\'synthetic-single-token\',\'ok\':1}`,
			secrets: []string{"synthetic-single-token"},
			want:    `{\'token\':\'[REDACTED]\',\'ok\':1}`,
		},
		{
			name:    "escaped_inner_quotes",
			input:   `{\"password\":\"synthetic-alpha\\\"beta\\\"gamma\",\"ok\":true}`,
			secrets: []string{"synthetic-alpha", "beta", "gamma"},
			want:    `{\"password\":\"[REDACTED]\",\"ok\":true}`,
		},
		{
			name:    "escaped_trailing_backslash",
			input:   `{\"api_key\":\"synthetic-slash\\\\\",\"ok\":true}`,
			secrets: []string{"synthetic-slash"},
			want:    `{\"api_key\":\"[REDACTED]\",\"ok\":true}`,
		},
		{
			name:    "escaped_json_numeric_and_explicit_settings",
			input:   `{\"token\":123456,\"max_tokens\":4096,\"use_token\":true}`,
			secrets: []string{"123456"},
			want:    `{\"token\":[REDACTED],\"max_tokens\":4096,\"use_token\":true}`,
		},
		{
			name:    "shell_escaped_double_quoted_value",
			input:   `bash -c "export API_KEY=\"synthetic-api-key\" && echo done"`,
			secrets: []string{"synthetic-api-key"},
			want:    `bash -c "export API_KEY=\"[REDACTED]\" && echo done"`,
		},
		{
			name:    "shell_escaped_single_quoted_value",
			input:   `ssh host "ACCESS_TOKEN=\'synthetic-access-token\' ./run.sh"`,
			secrets: []string{"synthetic-access-token"},
			want:    `ssh host "ACCESS_TOKEN=\'[REDACTED]\' ./run.sh"`,
		},
		{
			name:    "unterminated_escaped_value_preserves_outer_quote",
			input:   `bash -c "export API_KEY=\"unterminated-secret"`,
			secrets: []string{"unterminated-secret"},
			want:    `bash -c "export API_KEY=\"[REDACTED]"`,
		},
		{
			name:    "unterminated_escaped_value_with_trailing_backslash_preserves_outer_quote",
			input:   `bash -c "export API_KEY=\"unterminated-slash\\\\"`,
			secrets: []string{"unterminated-slash"},
			want:    `bash -c "export API_KEY=\"[REDACTED]"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := SanitizeShareText(tc.input)
			if err != nil {
				t.Fatalf("SanitizeShareText error: %v", err)
			}
			for _, secret := range tc.secrets {
				if strings.Contains(got, secret) {
					t.Errorf("secret %q leaked in %q", secret, got)
				}
			}
			if got != tc.want {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestShareProjectionRedactsEscapedJSONInToolUseAndResult(t *testing.T) {
	toolInput := map[string]string{
		"command": `curl -d "{\"api_key\":\"synthetic-tool-key\",\"password\":\"synthetic-tool-pw\"}" https://api.example.test`,
	}
	rawInput, err := json.Marshal(toolInput)
	if err != nil {
		t.Fatal(err)
	}
	sanitizedArgs, err := SanitizeShareArguments(rawInput)
	if err != nil {
		t.Fatalf("SanitizeShareArguments error: %v", err)
	}
	for _, secret := range []string{"synthetic-tool-key", "synthetic-tool-pw"} {
		if strings.Contains(sanitizedArgs, secret) {
			t.Fatalf("SanitizeShareArguments leaked %q in %s", secret, sanitizedArgs)
		}
	}
	var parsedArgs map[string]string
	if err := json.Unmarshal([]byte(sanitizedArgs), &parsedArgs); err != nil {
		t.Fatalf("SanitizeShareArguments produced invalid JSON %q: %v", sanitizedArgs, err)
	}

	resultText, err := json.Marshal(`logged body="{\"access_token\":\"synthetic-result-token\",\"ok\":true}"`)
	if err != nil {
		t.Fatal(err)
	}
	history := []byte(
		`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"role":"user","content":"Check the API"}}` + "\n" +
			`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":` + string(rawInput) + `}]}}` + "\n" +
			`{"type":"user","uuid":"r1","parentUuid":"a1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":` + string(resultText) + `}]}}` + "\n" +
			`{"type":"assistant","uuid":"a2","parentUuid":"r1","message":{"role":"assistant","content":[{"type":"text","text":"Done"}]}}` + "\n" +
			`{"type":"system","subtype":"turn_duration","uuid":"end1","parentUuid":"a2"}` + "\n",
	)
	proj, err := ProjectShareBytes(context.Background(), history, "synthetic-source", "synthetic-incarnation", nil)
	if err != nil || !proj.Complete || len(proj.Messages) != 2 {
		t.Fatalf("ProjectShareBytes: %+v %v", proj, err)
	}
	exec := proj.Messages[1].Message.Execution
	if len(exec) != 1 || len(exec[0].Results) != 1 {
		t.Fatalf("unexpected execution projection: %+v", exec)
	}
	for _, secret := range []string{"synthetic-tool-key", "synthetic-tool-pw"} {
		if strings.Contains(exec[0].Arguments, secret) {
			t.Fatalf("projected arguments leaked %q: %s", secret, exec[0].Arguments)
		}
	}
	if strings.Contains(exec[0].Results[0].Text, "synthetic-result-token") {
		t.Fatalf("projected tool result leaked secret: %s", exec[0].Results[0].Text)
	}
}
