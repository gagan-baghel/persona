package modapi

import (
	"context"
	"fmt"
)

// personalTodoExtensionScopeKey marks a PersonalTodoPort call made on behalf of an extension
// token. The hub has already authenticated the token and checked todos.read, and the module route
// sets the marker from the canonical X-Persona-Role header when its value is the extension role.
// The key is unexported so only this contract package sets and reads it.
type personalTodoExtensionScopeKey struct{}

// WithPersonalTodoExtensionScope marks ctx as an extension-scoped read of the personal to-dos.
// The core port applies the same "Never shown to extensions" hide-space filter as GET /api/v1/todos.
func WithPersonalTodoExtensionScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, personalTodoExtensionScopeKey{}, true)
}

// PersonalTodoExtensionScope reports whether ctx carries the extension visibility scope. A false
// result means an owner/full-role or in-process call, which sees every personal to-do unchanged.
func PersonalTodoExtensionScope(ctx context.Context) bool {
	scoped, _ := ctx.Value(personalTodoExtensionScopeKey{}).(bool)
	return scoped
}

// PersonalTodoIDs returns the stable ledger ids of items in order, for verdict reads and linked-task lookups.
func PersonalTodoIDs(items []PersonalTodo) []string {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = string(item.ID)
	}
	return ids
}

// PersonalTodoVisibility is the HideFromExtensions verdict the canonical to-do ledger told for one
// personal item. Its order mirrors the manager's todoVerdict (shown, untold, hidden); the generic
// FilterPersonalTodosForExtension reads the verdict by its numeric value so the core can pass its
// own verdict type without a conversion map.
type PersonalTodoVisibility uint8

const (
	// PersonalTodoShown: nothing of the item's history is in a space hidden from extensions.
	PersonalTodoShown PersonalTodoVisibility = iota
	// PersonalTodoUntold: the verdict cannot be told yet (an unlisted conversation or run). The
	// item is not exposed and the read fails closed rather than guessing.
	PersonalTodoUntold
	// PersonalTodoHidden: the item's history holds, or may hold, a hidden space's words. It is
	// omitted from the extension's collection.
	PersonalTodoHidden
)

// FilterPersonalTodosForExtension applies extension visibility verdicts to a List result. Verdicts
// are keyed by the item's string id and carry any uint8-backed verdict whose order matches
// PersonalTodoVisibility. It keeps only deterministically Shown items and omits Hidden ones. A
// store-wide verdict error (storeErr, for example the store cannot read FeedConversations), an
// Untold verdict, an unknown verdict, or an item with no verdict fails closed with
// ErrPersonalTodoUnavailable, so the route answers 503.
//
// The personal-todos collection has no partial marker, unlike GET /api/v1/todos (which returns
// partial=true and leaves untold rows out so a mirror keeps its copy). Silently dropping an
// undecidable item here could let an extension mirror mistake the gap for a deletion, so the whole
// read fails closed and is retried once the verdict can be told.
func FilterPersonalTodosForExtension[V ~uint8](items []PersonalTodo, verdicts map[string]V, storeErr error) ([]PersonalTodo, error) {
	if storeErr != nil {
		return nil, fmt.Errorf("%w: %w", ErrPersonalTodoUnavailable, storeErr)
	}
	out := make([]PersonalTodo, 0, len(items))
	for _, item := range items {
		v, decided := verdicts[string(item.ID)]
		if !decided {
			return nil, ErrPersonalTodoUnavailable
		}
		switch uint8(v) {
		case uint8(PersonalTodoShown):
			out = append(out, item)
		case uint8(PersonalTodoHidden):
			// Omitted from the extension's collection.
		default:
			// todoUntold or an unknown verdict: fail closed.
			return nil, ErrPersonalTodoUnavailable
		}
	}
	return out, nil
}
