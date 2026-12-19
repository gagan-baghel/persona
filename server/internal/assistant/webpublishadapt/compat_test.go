package webpublishadapt

import (
	"encoding/json"
	"testing"
)

func TestRedactedPublishPlanArgs(t *testing.T) {
	var input publishInput
	if err := decodeArguments(json.RawMessage(`{
		"action":"publish","enabled":false,"suggested_expiry_days":0,
		"title":"private","summary":"private","note":"private","html":"<p>private</p>",
		"source_path":"private/site","machine":"private","from_view":{"id":"private","version":7},
		"target_artifact_id":"private","key":"private","value":{"private":true}
	}`), &input); err != nil {
		t.Fatal(err)
	}
	got, err := input.redactedPlanArgs()
	const want = `{"action":"publish","enabled":false,"from_view":{},"html":"…","source_path":"…","suggested_expiry_days":0}`
	if err != nil || string(got) != want {
		t.Fatalf("extension received %s, %v", got, err)
	}
}
