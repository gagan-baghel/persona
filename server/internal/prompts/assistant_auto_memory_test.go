package prompts

import (
	"strings"
	"testing"
)

// With manager.json's assistant.auto_memory false (#31570) the assistant's instructions differ from the default only in
// the memory line: not to write memory, and to propose the user's own collaboration rules for lasting preferences.
func TestAssistantClaudeMDAutoMemoryOffSwapsOnlyTheMemoryLine(t *testing.T) {
	const (
		on  = "- auto memory：记下用户偏好、习惯、纠正、长期有用的事实和避坑做法，用户可在 App 查看修改。\n"
		off = "- Do not write memory: auto memory is off. When the user states a lasting preference or corrects how you work, propose adding it to the user's own collaboration rules instead (the user says where those live in Settings › Assistant › About me, or in their configuration).\n"
	)
	for _, d := range []AssistantClaudeMD{
		{},
		{Owner: "示例用户", Notes: "- 规约在示例仓库。", Language: "English", CollaborationRoles: true, NonClaude: true},
		{PromptRuntimeSlim: true, Language: "日本語", Machines: []AssistantMachine{{Name: "Server", ID: "server", Local: true}}},
	} {
		def := RenderAssistantClaudeMD(d)
		if strings.Count(def, on) != 1 || strings.Contains(def, off) {
			t.Fatalf("%+v: the default instructions lost the memory line", d)
		}
		d.AutoMemoryOff = true
		if got, want := RenderAssistantClaudeMD(d), strings.Replace(def, on, off, 1); got != want {
			t.Fatalf("%+v: with auto memory off the instructions changed beyond the memory line:\n%s", d, got)
		}
	}
}
