package phonetools

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCreateResultWithSourceLeavesOtherResultsUnchanged(t *testing.T) {
	for _, tc := range []struct {
		name, tool, text  string
		isError, attested bool
	}{
		{"legacy create", "phone_calendar_create_event", `{"id":"E1","title":"Dentist"}`, false, false},
		{"malformed JSON", "phone_calendar_create_event", `{"id":`, false, true},
		{"non-object JSON", "phone_reminders_create", `["created"]`, false, true},
		{"failed create", "phone_reminders_create", `{"error":"denied"}`, true, true},
		{"queued create", "phone_reminders_create", `{"id":"queue-1","tool":"phone_reminders_create","args":{"title":"Later"},"state":"queued"}`, false, true},
		{"unrelated tool", "phone_device_info", `{"id":"phone-1","name":"Pixel 9"}`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := proto.ToolResult{
				Content: []proto.Content{{Type: "text", Text: tc.text}},
				IsError: tc.isError,
			}
			if tc.attested {
				in.SourceDeviceName = "Pixel 9"
				in.SourceDevicePlatform = "android"
			}
			result := CreateResultWithSource(tc.tool, in)
			if result.IsError != tc.isError || len(result.Content) != 1 ||
				result.Content[0].Type != "text" || result.Content[0].Text != tc.text {
				t.Fatalf("result changed:\n got  %+v\n want text %q, is_error %t", result, tc.text, tc.isError)
			}
		})
	}
}

func TestCreateResultWithSourceUsesOnlyAttestedSource(t *testing.T) {
	for _, tc := range []struct {
		name, tool, payload        string
		attested                   bool
		sourceName, sourcePlatform string
		wantName, wantPlatform     string
	}{
		{
			name: "platform replaces an unattested name", tool: "phone_calendar_create_event",
			payload: `{"id":"42","title":"Dentist","source_device_name":"Work iPhone"}`, attested: true,
			sourcePlatform: "android", wantPlatform: "android",
		},
		{
			name: "name replaces an unattested platform", tool: "phone_calendar_create_event",
			payload: `{"id":"42","title":"Dentist","source_device_platform":"ios"}`, attested: true,
			sourceName: "Pixel 9", wantName: "Pixel 9",
		},
		{
			name: "an old hub drops a claimed identity", tool: "phone_calendar_create_event",
			payload: `{"id":"42","title":"Dentist","source_device_name":"Work iPhone","source_device_platform":"ios"}`,
		},
		{
			name: "blank attribution drops a claimed identity", tool: "phone_calendar_create_event",
			payload: `{"id":"42","title":"Dentist","source_device_name":"Work iPhone","source_device_platform":"ios"}`, attested: true,
			sourceName: "  ", sourcePlatform: "\t",
		},
		{
			name: "a queued receipt drops a claimed identity", tool: "phone_reminders_create",
			payload: `{"id":"queue-1","state":"queued","args":{"title":"Later"},"source_device_name":"Work iPhone","source_device_platform":"ios"}`, attested: true,
			sourceName: "Pixel 9", sourcePlatform: "android",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := proto.ToolResult{Content: []proto.Content{{Type: "text", Text: tc.payload}}}
			if tc.attested {
				in.SourceDeviceName = tc.sourceName
				in.SourceDevicePlatform = tc.sourcePlatform
			}
			result := CreateResultWithSource(tc.tool, in)
			var got, original map[string]any
			if err := json.Unmarshal([]byte(result.Content[0].Text), &got); err != nil {
				t.Fatalf("result text is not JSON: %q: %v", result.Content[0].Text, err)
			}
			if err := json.Unmarshal([]byte(tc.payload), &original); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{}
			for key, value := range original {
				if key != "source_device_name" && key != "source_device_platform" {
					want[key] = value
				}
			}
			if tc.wantName != "" {
				want["source_device_name"] = tc.wantName
			}
			if tc.wantPlatform != "" {
				want["source_device_platform"] = tc.wantPlatform
			}
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				t.Fatalf("result text = %s, want only attested source fields %s", gotJSON, wantJSON)
			}
		})
	}
}
