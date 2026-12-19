package extwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNotifyRequestValidate(t *testing.T) {
	long := strings.Repeat("长", NotifyTitleMost+1)
	for _, tc := range []struct {
		name, body, err, level string
	}{
		{"default level", `{"title":"t"}`, "", LevelActive},
		{"time-sensitive", `{"body":"b","level":"time-sensitive"}`, "", LevelTimeSensitive},
		{"empty", `{"title":"  ","body":""}`, "title or body is required", ""},
		{"critical refused", `{"title":"t","level":"critical"}`, "level must be", ""},
		{"passive refused", `{"title":"t","level":"passive"}`, "level must be", ""},
		{"session without machine", `{"title":"t","session_id":"s"}`, "go together", ""},
		{"title too long", `{"title":"` + long + `"}`, "too long", ""},
		{"id too long", `{"title":"t","id":"` + strings.Repeat("x", NotifyIDMost+1) + `"}`, "too long", ""},
		{"ui too long", `{"title":"t","ui":"` + strings.Repeat("u", notifyUIMost+1) + `"}`, "ui is too long", ""},
		{"state too long", `{"title":"t","state":"` + strings.Repeat("s", notifyStateMost+1) + `"}`, "state is too long", ""},
		{"actions max 3", `{"title":"t","actions":[{"id":"1","title":"a"},{"id":"2","title":"b"},{"id":"3","title":"c"},{"id":"4","title":"d"}]}`, "cannot have more than 3", ""},
		{"action id required", `{"title":"t","actions":[{"id":"","title":"a"}]}`, "action id is required", ""},
		{"action id too long", `{"title":"t","actions":[{"id":"` + strings.Repeat("i", notifyActionIDMost+1) + `","title":"a"}]}`, "action id is too long", ""},
		{"action id duplicate", `{"title":"t","actions":[{"id":"dup","title":"a"},{"id":"dup","title":"b"}]}`, "action ids must be unique", ""},
		{"action title required", `{"title":"t","actions":[{"id":"1","title":"  "}]}`, "action title is required", ""},
		{"action title too long", `{"title":"t","actions":[{"id":"1","title":"` + strings.Repeat("字", notifyActionTitleMost+1) + `"}]}`, "action title is too long", ""},
		{"action role bad", `{"title":"t","actions":[{"id":"1","title":"a","role":"unknown"}]}`, "role must be normal or destructive", ""},
		{"action placeholder too long", `{"title":"t","actions":[{"id":"1","title":"a","input":{"placeholder":"` + strings.Repeat("p", notifyActionInputPlaceholderMost+1) + `"}}]}`, "placeholder is too long", ""},
		{"valid actions", `{"title":"t","actions":[{"id":"raise","title":"预算加 ¥10"},{"id":"note","title":"回复","input":{"placeholder":"说点什么"}},{"id":"stop","title":"停用","role":"destructive","foreground":true}],"ui":"usage","state":"range=1d"}`, "", LevelActive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var r NotifyRequest
			if err := json.Unmarshal([]byte(tc.body), &r); err != nil {
				t.Fatal(err)
			}
			err := r.Validate()
			if tc.err == "" {
				if err != nil || r.Level != tc.level {
					t.Fatalf("err %v level %q", err, r.Level)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Fatalf("err %v, want %q", err, tc.err)
			}
		})
	}
}

func TestNotifyRouteValidation(t *testing.T) {
	for _, route := range []string{"", "/", "/reports/build?tab=all#latest", "/caf%C3%A9", "/" + strings.Repeat("a", 255)} {
		if err := (&NotifyRequest{Title: "Alert", Route: route}).Validate(); err != nil {
			t.Errorf("rejects %q: %v", route, err)
		}
	}
	for _, route := range []string{
		"reports", "//example.com", "https://example.com", "http://example.com", "javascript:alert(1)",
		"/a//b", "/a..b", "/a/../b", "/a b", "/a\tb", "/a\u00a0b", "/a\x7fb", `/\example.com`,
		"/%2fexample.com", "/%5cexample.com", "/%2e%2e/b", "/a%09b", "/a%20b", "/a%zz", "/" + strings.Repeat("a", 256),
	} {
		if err := (&NotifyRequest{Title: "Alert", Route: route}).Validate(); err == nil {
			t.Errorf("accepts %q", route)
		}
	}
}

// TestNotifyCategoriesValidate checks the category id shape in NotifyRequest.Validate.
func TestNotifyCategoriesValidate(t *testing.T) {
	for _, tc := range []struct {
		category string
		wantErr  bool
	}{
		{"", false},
		{"a", false},
		{"reminders", false},
		{"water-reminders", false},
		{"a_b-c", false},
		{strings.Repeat("a", 32), false}, // first char + 31 more
		{strings.Repeat("a", 33), true},  // 33 chars
		{"Reminders", true},              // uppercase
		{"-reminders", true},             // leading dash
		{"_reminders", true},             // leading underscore
		{"reminders!", true},
		{"reminders x", true},
		{"类别", true},
	} {
		var r NotifyRequest
		r.Title = "t"
		r.Category = tc.category
		err := r.Validate()
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "category is not a category id") {
				t.Fatalf("category %q: err=%v, want category id error", tc.category, err)
			}
		} else if err != nil {
			t.Fatalf("category %q: unexpected err %v", tc.category, err)
		}
	}
}
