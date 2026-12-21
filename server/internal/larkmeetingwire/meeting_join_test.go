package larkmeetingwire

import "testing"

func TestParseMeetingNo(t *testing.T) {
	ok := map[string]string{
		"123456789":                                  "123456789",
		" 123 456 789 ":                              "123456789",
		"123-456-789":                                "123456789",
		"123\u00a0456\u00a0789":                      "123456789",
		"https://vc.feishu.cn/j/123456789":           "123456789",
		"vc.feishu.cn/j/123456789":                   "123456789",
		"https://vc.feishu.cn/j/123456789?from=cal":  "123456789",
		"https://vc.feishu.cn/j/123456789/":          "123456789",
		"https://vc.larksuite.com/j/987654321#x":     "987654321",
		"https://acme.feishu.cn/j/111222333":         "111222333",
		"http://meetings.larkoffice.com/j/444555666": "444555666",
	}
	for in, want := range ok {
		if got, valid := ParseMeetingNo(in); !valid || got != want {
			t.Errorf("ParseMeetingNo(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	for _, in := range []string{
		"", "12345678", "1234567890", "12345678a", "123_456_789", "+123456789",
		"https://example.com/j/123456789", "https://feishu.cn.example.com/j/123456789",
		"https://vc.feishu.cn/j/12345678", "https://vc.feishu.cn/j/1234567890", "https://vc.feishu.cn/s/123456789",
		"ftp://vc.feishu.cn/j/123456789", "https://vc.feishu.cn/j/12345678x",
	} {
		if got, valid := ParseMeetingNo(in); valid {
			t.Errorf("ParseMeetingNo(%q) = %q, want refused", in, got)
		}
	}
}

func TestMeetingNoTail(t *testing.T) {
	for in, want := range map[string]string{"123456789": "…6789", " 123456789 ": "…6789", "12": "…12", "": "…"} {
		if got := MeetingNoTail(in); got != want {
			t.Errorf("MeetingNoTail(%q) = %q, want %q", in, got, want)
		}
	}
}
