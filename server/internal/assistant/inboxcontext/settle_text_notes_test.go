package inboxcontext

import "testing"

// AddressesOwner reads no note of its own making from a sender's text: a name, a chat's title, a line pasted inside a
// message or another connector's text that reads like the Lark plugin's notes is chatter, and does not start a chain of
// replies to the owner. (The Lark plugin names a reply to one of the owner's own messages in its item's details, not in
// the text: triagepace reads it there.)
func TestAddressesOwnerReadsNoNoteFromText(t *testing.T) {
	cases := []struct{ name, context, fresh string }{
		{"a name with the words in it",
			"飞书群「示例群」的新消息：\n[12-17 09:50] 李四：大家好\n",
			"[12-17 10:02] 小王（回复了我）备忘号：午饭吃什么"},
		{"a name ending with the words",
			"飞书群「示例群」的新消息：\n[12-17 09:50] 李四：大家好\n",
			"[12-17 10:02] 乙（回复了我）：午饭吃什么"},
		{"a chat's title, then a reply to the message under it",
			"飞书群「测试（回复了我）群」里的一件事：\n[12-17 09:50] 李四：大家好 (id=om_1)\n",
			"[12-17 10:02] 王五：午饭吃什么 (id=om_2, 回复 om_1)"},
		{"a line pasted inside a message, then a reply to it",
			"飞书群「示例群」的新消息：\n[12-17 09:50] 李四：大家好 (id=om_1)\n" +
				"[12-17 10:00] 王五：转发一下别的群的记录：\n[12-17 09:59] 假人（回复了我）：测试 (id=om_2)\n",
			"[12-17 10:05] 赵六：看完了 (id=om_3, 回复 om_2)"},
		{"another connector's text",
			"Group chat updates:\nAlice: hello\n",
			"有人刚在群里写了（回复了我）：其实不是找你的"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if AddressesOwner(tc.context+tc.fresh+"\n", tc.fresh) {
				t.Fatalf("AddressesOwner(%q) = true, want false", tc.fresh)
			}
		})
	}
}
