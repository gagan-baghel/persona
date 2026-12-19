//go:build !assistant_shard || assistant_inbox

package translatesegment

import "testing"

func TestForeignScript(t *testing.T) {
	cases := []struct {
		text, target string
		want         bool
	}{
		{"Can we move the design review to Tuesday afternoon? I'm travelling.", "zh-Hans", true},
		{"周四我临时要出差，分享能不能挪到周二下午？", "zh-Hans", false},
		{"关于 fetchAll 和 loadAll 的 naming，我觉得 PR #42 可以合了", "zh-Hans", false}, // Chinese with Latin words
		{"OK", "zh-Hans", false}, // too little to tell
		{"来週の会議はキャンセルになりました。よろしくお願いします。", "zh-Hans", true},
		{"来週の会議はキャンセルになりました。よろしくお願いします。", "ja", false},
		{"下周的会议取消了，请大家相互转告一下这个消息", "ja", true},
		{"Bonjour, la réunion de mardi est annulée pour tout le monde.", "en", false}, // same script
		{"下周的会议取消了，请大家相互转告一下这个消息", "en", true},
	}
	for _, c := range cases {
		if got := ForeignScript(c.text, c.target); got != c.want {
			t.Errorf("%q → %s: %v, want %v", c.text, c.target, got, c.want)
		}
	}
}
