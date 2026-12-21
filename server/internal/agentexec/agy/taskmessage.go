package agy

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

// taskMessageRead: a message file is read up to this many bytes (its sender and first words are at the start).
const taskMessageRead = 4 << 10

// ReadTaskMessage reads one message file of conversation: the task whose end it reports (from <conversation>/task-N,
// "Task id … finished" or "Task id … was canceled"), or the time of a restart notice (from system,
// "… stopped due to server restart"). ok is false for a file that could not be read or is not complete yet.
func ReadTaskMessage(path, conversation string) (task string, restart time.Time, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return "", time.Time{}, false
	}
	defer f.Close()
	head := make([]byte, taskMessageRead)
	k, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", time.Time{}, false
	}
	head = head[:k]
	if k == 0 {
		return "", time.Time{}, false
	}
	if k < taskMessageRead && !bytes.HasSuffix(bytes.TrimSpace(head), []byte{'}'}) {
		return "", time.Time{}, false
	}
	sender := taskMessageField(head, "sender")
	content := taskMessageField(head, "content")
	switch {
	case strings.HasPrefix(sender, conversation+"/") && taskEndedContent(content):
		if name := strings.TrimPrefix(sender, conversation+"/"); agyTaskName.MatchString(name) {
			task = name
		}
	case sender == "system" && strings.Contains(content, "stopped due to server restart"):
		if t, err := time.Parse(time.RFC3339Nano, taskMessageField(head, "timestamp")); err == nil {
			restart = t
		}
	}
	return task, restart, true
}

// taskEndedContent reports whether a task message's content announces that the task has ended: finished, failed,
// canceled, killed or stopped, the ends the transcript's task list knows too (agyTaskEnd). Only the first line is
// checked so command output after a newline cannot match.
func taskEndedContent(content string) bool {
	if !strings.HasPrefix(content, "Task id ") {
		return false
	}
	line, _, _ := strings.Cut(content, "\n")
	return agyTaskEndIn(line) != nil
}

// taskMessageField is a string field of a message file's first bytes, read up to the cut when the file is longer: its
// sender, timestamp and the start of its content come before the rest of a long output.
func taskMessageField(head []byte, name string) string {
	key := []byte(`"` + name + `":`)
	i := bytes.Index(head, key)
	if i < 0 {
		return ""
	}
	rest := bytes.TrimLeft(head[i+len(key):], " ")
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	var b strings.Builder
	for j := 1; j < len(rest); j++ {
		c := rest[j]
		switch {
		case c == '"':
			return b.String()
		case c == '\\' && j+1 < len(rest):
			j++
			switch rest[j] {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				b.WriteByte(rest[j]) // \" \\ \/ as themselves; \u escapes are kept as written, never needed here
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String() // cut at the read's end: what came is enough
}
