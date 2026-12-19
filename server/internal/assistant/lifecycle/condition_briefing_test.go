package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

type conditionBriefStore struct {
	rows []assistantwire.TodoConditionBrief
	err  error
}

func (s conditionBriefStore) ListClearedTodoConditions(context.Context) ([]assistantwire.TodoConditionBrief, error) {
	return s.rows, s.err
}

func TestConditionBriefLinesDedupAndReadFailure(t *testing.T) {
	row := assistantwire.TodoConditionBrief{TodoID: "todo_ask_disk", Title: "Disk decision", Summary: "/data: free_bytes=200"}
	st := conditionBriefStore{rows: []assistantwire.TodoConditionBrief{row, row}}
	for _, lang := range []i18n.Lang{"en", "zh-Hans", "ja"} {
		lines := ConditionBriefLines(context.Background(), st, lang)
		if len(lines) != 1 || !strings.Contains(lines[0], row.Summary) || strings.Contains(lines[0], "assistant-reports.") {
			t.Fatalf("%s: %v", lang, lines)
		}
	}
	st.err = errors.New("unavailable")
	if lines := ConditionBriefLines(context.Background(), st, "en"); len(lines) != 0 {
		t.Fatal(lines)
	}
	if lines := ConditionBriefLines(context.Background(), nil, "en"); len(lines) != 0 {
		t.Fatal(lines)
	}
}
