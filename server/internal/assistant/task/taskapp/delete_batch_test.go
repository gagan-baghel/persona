package taskapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func TestParseDeleteIDs(t *testing.T) {
	for _, tc := range []struct {
		name string
		args string
		want []string
	}{
		{"single", `{"id":" todo_one "}`, []string{"todo_one"}},
		{"ordered distinct", `{"ids":["todo_two","todo_one"," todo_two ","todo_three","todo_one"]}`, []string{"todo_two", "todo_one", "todo_three"}},
		{"missing", `{}`, nil},
		{"both", `{"id":"todo_one","ids":["todo_two"]}`, nil},
		{"both with empty id", `{"id":"","ids":["todo_two"]}`, nil},
		{"both with empty array", `{"id":"todo_one","ids":[]}`, nil},
		{"both with null array", `{"id":"todo_one","ids":null}`, nil},
		{"empty array", `{"ids":[]}`, nil},
		{"blank id", `{"id":"\t  "}`, nil},
		{"blank entry", `{"ids":["todo_one","\u3000"]}`, nil},
		{"null id", `{"id":null}`, nil},
		{"null entry", `{"ids":[null]}`, nil},
		{"wrong type", `{"ids":"todo_one"}`, nil},
		{"malformed arguments", `{"id":`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDeleteIDs(json.RawMessage(tc.args))
			if (err != nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestParseDeleteIDsLimitsDistinctIDs(t *testing.T) {
	ids := make([]string, 100)
	for i := range ids {
		ids[i] = fmt.Sprintf("todo_%d", i)
	}
	parse := func(requested []string) ([]string, error) {
		t.Helper()
		args, err := json.Marshal(map[string][]string{"ids": requested})
		if err != nil {
			t.Fatal(err)
		}
		return parseDeleteIDs(args)
	}
	if got, err := parse(append(slices.Clone(ids), ids...)); err != nil || !slices.Equal(got, ids) {
		t.Fatalf("100 distinct IDs with duplicates: %v, %v", got, err)
	}
	if got, err := parse(append(ids, "todo_extra")); err == nil || got != nil {
		t.Fatalf("101 distinct IDs proceeded: %v, %v", got, err)
	}
}

func TestDeleteBatchConfirmationPreview(t *testing.T) {
	long := strings.Repeat("書", 70)
	batch := DeleteBatch{targets: []deleteTarget{{"todo_a", "Clean the desk"}, {"todo_b", long},
		{"todo_c", "Return\n books"}, {"todo_d", "Hidden title"}}}
	for _, tc := range []struct {
		lang i18n.Lang
		head string
		more string
	}{
		{i18n.En, "Permanently delete 4 to-dos?", "and 1 more"},
		{i18n.ZhHans, "永久删除 4 条待办？", "另有 1 条"},
		{i18n.Ja, "4件のToDoを完全に削除しますか？", "ほか1件"},
	} {
		got := batch.Confirmation(tc.lang)
		lines := strings.Split(got, "\n")
		if !utf8.ValidString(got) || len(lines) != 5 || lines[0] != tc.head || lines[1] != "Clean the desk" ||
			lines[2] != strings.Repeat("書", 32)+"…" || lines[3] != "Return books" || lines[4] != tc.more {
			t.Errorf("%s preview: %q", tc.lang, got)
		}
	}
}

func TestDeleteBatchReportsWhatWasDeleted(t *testing.T) {
	batch := DeleteBatch{targets: []deleteTarget{{"todo_a", "First"}, {"todo_b", "Gone"}, {"todo_c", "Third"}, {"todo_d", "Last"}}}
	busy := errors.New("task is busy")
	for _, failure := range []error{nil, busy} {
		var calls []string
		got, err := batch.Delete(t.Context(), func(_ context.Context, id string) error {
			calls = append(calls, id)
			switch id {
			case "todo_b":
				return fmt.Errorf("removed concurrently: %w", db.ErrTodoNotFound)
			case "todo_c":
				return failure
			}
			return nil
		})
		if !errors.Is(err, failure) {
			t.Fatalf("delete error: %v, want %v", err, failure)
		}
		wantCalls := []string{"todo_a", "todo_b", "todo_c", "todo_d"}
		if err == nil {
			if !strings.Contains(got, "Deleted 3 of 4 to-dos. Already gone: 1.") || !strings.Contains(got, `todo_d "Last"`) {
				t.Errorf("completed result: %q", got)
			}
		} else {
			wantCalls = wantCalls[:3]
			if !strings.Contains(err.Error(), "Deleted 1 of 4 to-dos. Already gone: 1.") ||
				!strings.Contains(err.Error(), `todo_a "First"`) || !strings.Contains(err.Error(), `could not delete todo_c "Third"`) ||
				strings.Contains(err.Error(), "todo_d") {
				t.Errorf("partial result: %v", err)
			}
		}
		if !slices.Equal(calls, wantCalls) {
			t.Errorf("delete order %v, want %v", calls, wantCalls)
		}
	}
}
