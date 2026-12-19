package taskapp

import "testing"

func TestTerminalResumeLabelsInDecisionOptions(t *testing.T) {
	for _, tc := range []struct {
		label  string
		manual bool
	}{
		{"Resume the Agent on its terminal page", true},
		{"Resume on a terminal page", true},
		{"Open terminal and resume release-42", false},
		{"Open terminal and resume Agent", true},
		{"Manually resume on its terminal page", true},
		{"Use terminal Resume", true},
		{"Resume the session in the terminal", true},
		{"Open the terminal and resume the session", true},
		{"在终端上恢复 Agent", true},
		{"在终端点 Resume", true},
		{"ターミナルでエージェントを再開", true},
		{"ターミナルで Resume を押す", true},
		{"Do not resume on the terminal; continue in this conversation.", false},
		{"Resume the rollout without opening a terminal.", false},
		{"Open terminal and resume the build", false},
		{"Resume debugging in the terminal", false},
		{"Open terminal and resume compilation", false},
		{"不在终端恢复，启动新 Agent", false},
		{"放弃终端恢复，改开替代方案", false},
		{"恢复终端连接测试", false},
		{"在终端恢复连接测试", false},
		{"ターミナルで再開せず新規エージェントを起動", false},
		{"ターミナル設定を戻してビルドを再開", false},
	} {
		if got, _ := TerminalResumeInstruction(tc.label, func(string) bool { return false }); got != tc.manual {
			t.Errorf("terminalResumeLabel(%q) = %v, want %v", tc.label, got, tc.manual)
		}
	}
}
