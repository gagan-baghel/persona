package visualevidence

import (
	"strings"
	"testing"
)

func TestRejectCodeClasses(t *testing.T) {
	cases := []struct {
		name        string
		imgKey      string
		uploadError string
		want        string
	}{
		{"outside root", "", "invalid_path", "invalid_path"},
		{"wrong type", "", "invalid_format", "invalid_format"},
		{"too large", "", "too_large", "too_large"},
		{"unreadable", "", "read_failed", "read_failed"},
		{"todo image", "", "todo_image_unavailable", "todo_image_unavailable"},
		{"uploaded key wins", "img_v3_allowed", "invalid_path", ""},
		{"timeout transient", "", "timeout", ""},
		{"upload failed transient", "", "upload_failed", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RejectCode(tc.imgKey, tc.uploadError); got != tc.want {
				t.Fatalf("RejectCode = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRejectionNoticeNamesLabelsAndReasonsWithoutPaths(t *testing.T) {
	labels := []string{"Allowed", "Outside scratch"}
	imgKeys := []string{"img_v3_x", ""}
	errs := []string{"", "invalid_path"}
	notice := RejectionNotice(2, func(i int) (string, string, string) {
		return labels[i], imgKeys[i], errs[i]
	})
	for _, want := range []string{"Outside scratch", "Visual evidence warning", "Image unavailable"} {
		if !strings.Contains(notice, want) {
			t.Errorf("notice missing %q:\n%s", want, notice)
		}
	}
	if strings.Contains(notice, "/secret/outside.png") {
		t.Errorf("notice must not contain the path:\n%s", notice)
	}
	if n := RejectionNotice(0, nil); n != "" {
		t.Fatalf("empty notice = %q, want empty", n)
	}
}
