package agy

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two agy conversations: the one whose messages are read, and another.
const (
	testConversation  = "11111111-2222-4333-8444-555555555555"
	otherConversation = "22222222-3333-4444-8555-666666666666"
)

// readTaskMessageNote is ReadTaskMessage as one value the cases compare.
func readTaskMessageNote(path, conversation string) (struct {
	task    string
	restart time.Time
}, bool) {
	task, restart, ok := ReadTaskMessage(path, conversation)
	return struct {
		task    string
		restart time.Time
	}{task, restart}, ok
}

// A message file is read from its first bytes: a task's end from its sender and its first words, a restart notice
// with its time; anything else says nothing.
func TestReadTaskMessage(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ended := write("e.json", `{"id":"e", "recipient":"`+testConversation+`", "sender":"`+testConversation+`/task-52", "priority":"MESSAGE_PRIORITY_HIGH", "content":"Task id \"`+testConversation+`/task-52\" finished with result:\nCommand exited with code 0.`+strings.Repeat("x", 8<<10)+`"}`)
	if m, ok := readTaskMessageNote(ended, testConversation); !ok || m.task != "task-52" || !m.restart.IsZero() {
		t.Fatalf("end: %+v ok=%v", m, ok)
	}
	canceled := write("c1.json", `{"id":"c1", "recipient":"`+testConversation+`", "sender":"`+testConversation+`/task-53", "priority":"MESSAGE_PRIORITY_HIGH", "content":"Task id \"`+testConversation+`/task-53\" was canceled with result:\nTool execution was canceled\n"}`)
	if m, ok := readTaskMessageNote(canceled, testConversation); !ok || m.task != "task-53" || !m.restart.IsZero() {
		t.Fatalf("canceled: %+v ok=%v", m, ok)
	}
	cancelled := write("c2.json", `{"id":"c2", "recipient":"`+testConversation+`", "sender":"`+testConversation+`/task-54", "priority":"MESSAGE_PRIORITY_HIGH", "content":"Task id \"`+testConversation+`/task-54\" was cancelled with result:\nTool execution was cancelled\n"}`)
	if m, ok := readTaskMessageNote(cancelled, testConversation); !ok || m.task != "task-54" || !m.restart.IsZero() {
		t.Fatalf("cancelled: %+v ok=%v", m, ok)
	}
	for i, how := range []string{"failed", "was killed", "was stopped"} {
		task := fmt.Sprintf("task-%d", 60+i)
		p := write(task+".json", `{"id":"x", "recipient":"`+testConversation+`", "sender":"`+testConversation+`/`+task+`", "content":"Task id \"`+testConversation+`/`+task+`\" `+how+` with result:\nCommand exited with code 1."}`)
		if m, ok := readTaskMessageNote(p, testConversation); !ok || m.task != task {
			t.Fatalf("%s: %+v ok=%v", how, m, ok)
		}
	}
	restart := write("r.json", `{"id":"r", "recipient":"`+testConversation+`", "sender":"system", "timestamp":"2026-11-24T06:15:30.537038Z", "content":"[Notice] All your subagents and background tasks have been stopped due to server restart."}`)
	if m, ok := readTaskMessageNote(restart, testConversation); !ok || m.task != "" || !m.restart.Equal(time.Date(2026, 11, 24, 6, 15, 30, 537038000, time.UTC)) {
		t.Fatalf("restart: %+v ok=%v", m, ok)
	}
	user := write("u.json", `{"id":"u", "recipient":"`+testConversation+`", "sender":"user", "content":"Task id is what?"}`)
	other := write("o.json", `{"id":"o", "recipient":"`+testConversation+`", "sender":"`+otherConversation+`/task-1", "content":"Task id \"x\" finished"}`)
	otherCanceled := write("oc.json", `{"id":"oc", "recipient":"`+testConversation+`", "sender":"`+otherConversation+`/task-2", "content":"Task id \"x\" was canceled with result:\nTool execution was canceled"}`)
	stillRunning := write("s.json", `{"id":"s", "recipient":"`+testConversation+`", "sender":"`+testConversation+`/task-55", "content":"Task id \"`+testConversation+`/task-55\" is still running:\nprevious step was canceled"}`)
	for _, p := range []string{user, other, otherCanceled, stillRunning} {
		if m, ok := readTaskMessageNote(p, testConversation); !ok || m.task != "" || !m.restart.IsZero() {
			t.Fatalf("%s: %+v ok=%v", p, m, ok)
		}
	}
	empty := write("empty.json", "")
	truncated := write("trunc.json", `{"id":"t","sender":"user"`)
	for _, p := range []string{empty, truncated, filepath.Join(dir, "missing.json")} {
		if _, ok := readTaskMessageNote(p, testConversation); ok {
			t.Fatalf("%s: expected ok=false", p)
		}
	}
}
