package node

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// Every reply of spec/fixtures/reply-language leaves the node with the language the fixture names (none when it
// names none), clipped ones read without the clip note; the web and the iPhone read the same file for the button.
func TestMarkTextLangFollowsTheReplyLanguageFixture(t *testing.T) {
	raw, err := os.ReadFile("../../../spec/fixtures/reply-language/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name  string `json:"name"`
			Input struct {
				Text     string `json:"text"`
				FullSize int    `json:"full_size"`
			} `json:"input"`
			Expected struct {
				Lang *string `json:"lang"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Cases) == 0 {
		t.Fatalf("cases: %v", err)
	}
	for _, c := range doc.Cases {
		got := []proto.Item{{ID: "a", Role: "assistant", Kind: proto.KindText, Text: c.Input.Text, FullSize: c.Input.FullSize}}
		markTextLang(got)
		want := ""
		if c.Expected.Lang != nil {
			want = *c.Expected.Lang
		}
		if got[0].TextLang != want {
			t.Errorf("%s: text_lang = %q, want %q", c.Name, got[0].TextLang, want)
		}
	}
}

// Only assistant text is marked: not the user's words, tool output, notices, or a quiet heartbeat the hub rewrites in
// the reader's language.
func TestMarkTextLangMarksOnlyReplies(t *testing.T) {
	const zh = "我把设置页的布局重新整理了一遍，常用的选项放到了最上面。" // i18n-ignore: reply language fixture.
	items := []proto.Item{
		{ID: "1", Role: "user", Kind: proto.KindText, Text: zh},
		{ID: "2", Role: "assistant", Kind: proto.KindToolResult, Text: zh},
		{ID: "3", Role: "assistant", Kind: proto.KindNotice, Text: zh},
		{ID: "4", Role: "assistant", Kind: proto.KindText, Text: zh, CodexHeartbeatQuiet: true},
		{ID: "5", Role: "assistant", Kind: proto.KindText, Text: zh},
	}
	markTextLang(items)
	for _, it := range items[:4] {
		if it.TextLang != "" {
			t.Errorf("item %s marked %q", it.ID, it.TextLang)
		}
	}
	if items[4].TextLang != "zh" {
		t.Errorf("reply: %q", items[4].TextLang)
	}
	if out, _ := json.Marshal(items[0]); bytes.Contains(out, []byte("text_lang")) {
		t.Errorf("an unmarked item carries text_lang: %s", out)
	}
}

// The paths that hand items to the hub mark replies: a transcript's pages and pushes (echoed), a runtime's pages
// (processRuntimeItemsPayload) and its pushes (markTextLangRaw); the hub only forwards text_lang.
func TestItemPathsToTheHubMarkReplyLanguage(t *testing.T) {
	const ja = "設定画面のレイアウトを整理して、よく使う項目を一番上に移動しました。" // i18n-ignore: reply language fixture.
	n := remoteTestNode(t)
	reply := func() []proto.Item {
		return []proto.Item{{ID: "u", Role: "user", Kind: proto.KindText, Text: ja}, {ID: "a", Role: "assistant", Kind: proto.KindText, Text: ja}}
	}
	if got := n.echoed("s1", nil, reply()); got[0].TextLang != "" || got[1].TextLang != "ja" {
		t.Fatalf("transcript items: %+v", got)
	}
	page, _ := json.Marshal(map[string]any{"items": reply(), "has_more": false, "extra": "kept"})
	var out struct {
		Items []proto.Item `json:"items"`
		Extra string       `json:"extra"`
	}
	if err := json.Unmarshal(n.processRuntimeItemsPayload("s1", page, runtimeCallParams{}), &out); err != nil ||
		len(out.Items) != 2 || out.Items[1].TextLang != "ja" || out.Items[0].TextLang != "" || out.Extra != "kept" {
		t.Fatalf("runtime page: %+v (%v)", out, err)
	}
	out = struct {
		Items []proto.Item `json:"items"`
		Extra string       `json:"extra"`
	}{}
	if err := json.Unmarshal(markTextLangRaw(page, "items"), &out); err != nil || out.Items[1].TextLang != "ja" || out.Extra != "kept" {
		t.Fatalf("runtime push: %+v (%v)", out, err)
	}
	noReply, _ := json.Marshal(map[string]any{"items": []proto.Item{{ID: "u", Role: "user", Kind: proto.KindText, Text: ja}}})
	if got := markTextLangRaw(noReply, "items"); !bytes.Equal(got, noReply) {
		t.Fatalf("a batch without a reply was rewritten: %s", got)
	}
}
