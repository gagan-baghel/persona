package modapi

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestPersonalTodoVisibilityOrderMirrorsLedgerVerdicts(t *testing.T) {
	// The assistant root passes its own uint8-backed todoVerdict by numeric value; pin the order so
	// a reorder cannot silently map shown/untold/hidden onto each other.
	if PersonalTodoShown != 0 || PersonalTodoUntold != 1 || PersonalTodoHidden != 2 {
		t.Fatalf("visibility order changed: shown=%d untold=%d hidden=%d",
			PersonalTodoShown, PersonalTodoUntold, PersonalTodoHidden)
	}
}

func TestPersonalTodoExtensionScopeMarker(t *testing.T) {
	if PersonalTodoExtensionScope(context.Background()) {
		t.Fatal("plain context must not be extension-scoped")
	}
	ctx := WithPersonalTodoExtensionScope(context.Background())
	if !PersonalTodoExtensionScope(ctx) {
		t.Fatal("marked context must be extension-scoped")
	}
	if !PersonalTodoExtensionScope(WithPersonalTodoExtensionScope(ctx)) {
		t.Fatal("double marking must stay scoped")
	}
}

// rootVerdict stands in for the assistant root's private todoVerdict (same uint8 order).
type rootVerdict uint8

func TestPersonalTodoIDs(t *testing.T) {
	got := PersonalTodoIDs([]PersonalTodo{{ID: "a"}, {ID: "b"}, {ID: "c"}})
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ids = %v, want %v", got, want)
	}
	if got := PersonalTodoIDs(nil); len(got) != 0 {
		t.Fatalf("nil items gave %v", got)
	}
}

func TestFilterPersonalTodosForExtension(t *testing.T) {
	item := func(id string) PersonalTodo { return PersonalTodo{ID: PersonalTodoID(id), Title: id} }

	t.Run("keeps only shown and omits hidden", func(t *testing.T) {
		verdicts := map[string]PersonalTodoVisibility{
			"shown":  PersonalTodoShown,
			"hidden": PersonalTodoHidden,
		}
		got, err := FilterPersonalTodosForExtension(
			[]PersonalTodo{item("shown"), item("hidden")}, verdicts, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 1 || got[0].ID != "shown" {
			t.Fatalf("got %v, want only the shown item", got)
		}
	})

	t.Run("accepts the root verdict type directly", func(t *testing.T) {
		verdicts := map[string]rootVerdict{"shown": 0, "hidden": 2}
		got, err := FilterPersonalTodosForExtension(
			[]PersonalTodo{item("shown"), item("hidden")}, verdicts, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 1 || got[0].ID != "shown" {
			t.Fatalf("got %v, want only the shown item", got)
		}
	})

	t.Run("untold fails closed", func(t *testing.T) {
		verdicts := map[string]PersonalTodoVisibility{
			"shown":  PersonalTodoShown,
			"untold": PersonalTodoUntold,
		}
		got, err := FilterPersonalTodosForExtension(
			[]PersonalTodo{item("shown"), item("untold")}, verdicts, nil)
		if !errors.Is(err, ErrPersonalTodoUnavailable) {
			t.Fatalf("err=%v, want ErrPersonalTodoUnavailable for todoUntold", err)
		}
		if got != nil {
			t.Fatalf("got items %v, want nil on fail-closed verdict", got)
		}
	})

	t.Run("undecided id fails closed", func(t *testing.T) {
		verdicts := map[string]PersonalTodoVisibility{"shown": PersonalTodoShown}
		_, err := FilterPersonalTodosForExtension(
			[]PersonalTodo{item("shown"), item("missing")}, verdicts, nil)
		if !errors.Is(err, ErrPersonalTodoUnavailable) {
			t.Fatalf("err=%v, want ErrPersonalTodoUnavailable for an undecided id", err)
		}
	})

	t.Run("store error fails closed and preserves the cause", func(t *testing.T) {
		storeErr := errors.New("this store cannot tell the conversations of a to-do's history")
		got, err := FilterPersonalTodosForExtension(
			[]PersonalTodo{item("shown")},
			map[string]PersonalTodoVisibility{"shown": PersonalTodoShown},
			storeErr,
		)
		if !errors.Is(err, ErrPersonalTodoUnavailable) {
			t.Fatalf("err=%v, want wrapped ErrPersonalTodoUnavailable", err)
		}
		if !errors.Is(err, storeErr) {
			t.Fatalf("err=%v, want the underlying store error preserved", err)
		}
		if got != nil {
			t.Fatalf("got items %v, want nil on fail-closed store error", got)
		}
	})

	t.Run("all shown keeps every item", func(t *testing.T) {
		all := []PersonalTodo{item("a"), item("b"), item("c")}
		verdicts := map[string]PersonalTodoVisibility{
			"a": PersonalTodoShown, "b": PersonalTodoShown, "c": PersonalTodoShown,
		}
		got, err := FilterPersonalTodosForExtension(all, verdicts, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != len(all) {
			t.Fatalf("got %d items, want %d", len(got), len(all))
		}
	})

	t.Run("empty list is empty without verdicts", func(t *testing.T) {
		got, err := FilterPersonalTodosForExtension[PersonalTodoVisibility](nil, nil, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(got) != 0 {
			t.Fatalf("got %d items, want 0", len(got))
		}
	})
}
