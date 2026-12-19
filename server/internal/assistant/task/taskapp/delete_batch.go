package taskapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

const maxDeleteIDs = 100

type deleteTarget struct {
	id    string
	title string
}

// DeleteBatch holds the ordered targets resolved before asking for confirmation.
type DeleteBatch struct {
	targets []deleteTarget
}

// ResolveDeleteBatch validates the request and reads each target's title for the confirmation and result.
func ResolveDeleteBatch(args json.RawMessage, lookupTitle func(id string) (string, bool)) (DeleteBatch, error) {
	ids, err := parseDeleteIDs(args)
	if err != nil {
		return DeleteBatch{}, err
	}
	targets := make([]deleteTarget, 0, len(ids))
	for _, id := range ids {
		title, ok := lookupTitle(id)
		if !ok {
			return DeleteBatch{}, fmt.Errorf("to-do %q: %w", id, db.ErrTodoNotFound)
		}
		targets = append(targets, deleteTarget{id: id, title: title})
	}
	return DeleteBatch{targets: targets}, nil
}

func parseDeleteIDs(args json.RawMessage) ([]string, error) {
	// Keep presence separate from the value so a second field still conflicts when it is empty or null.
	var in struct {
		ID  json.RawMessage `json:"id"`
		IDs json.RawMessage `json:"ids"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return nil, fmt.Errorf("arguments: %w", err)
	}
	if (in.ID == nil) == (in.IDs == nil) {
		return nil, errors.New("provide exactly one of id or ids")
	}
	var ids []string
	if in.ID != nil {
		var id string
		if err := json.Unmarshal(in.ID, &id); err != nil {
			return nil, fmt.Errorf("id: %w", err)
		}
		ids = []string{id}
	} else if err := json.Unmarshal(in.IDs, &ids); err != nil {
		return nil, fmt.Errorf("ids: %w", err)
	}
	if len(ids) == 0 {
		return nil, errors.New("ids must contain at least one ID")
	}
	unique := make([]string, 0, min(len(ids), maxDeleteIDs))
	seen := make(map[string]bool, cap(unique))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil, errors.New("each ID must be non-empty")
		}
		if seen[id] {
			continue
		}
		if len(unique) == maxDeleteIDs {
			return nil, fmt.Errorf("ids can contain at most %d distinct IDs", maxDeleteIDs)
		}
		seen[id] = true
		unique = append(unique, id)
	}
	return unique, nil
}

// Confirmation renders the single-item card or a short preview of the batch.
func (b DeleteBatch) Confirmation(lang i18n.Lang) string {
	if len(b.targets) == 1 {
		return i18n.T(lang, "assistant-todos.delete_card", i18n.Args{"title": textfmt.Clip(b.targets[0].title, 80)})
	}
	const previewLimit = 3
	var preview []string
	for _, target := range b.targets[:min(previewLimit, len(b.targets))] {
		preview = append(preview, textfmt.Clip(textfmt.OneLine(target.title), 32))
	}
	if remaining := len(b.targets) - len(preview); remaining > 0 {
		preview = append(preview, i18n.T(lang, "assistant-todos.delete_batch_more", i18n.Args{"count": remaining}))
	}
	return i18n.T(lang, "assistant-todos.delete_batch_card", i18n.Args{"count": len(b.targets), "preview": strings.Join(preview, "\n")})
}

// Delete applies an approved batch in request order and reports how far it got.
func (b DeleteBatch) Delete(ctx context.Context, remove func(context.Context, string) error) (string, error) {
	if len(b.targets) == 1 {
		target := b.targets[0]
		if err := remove(ctx, target.id); err != nil {
			if errors.Is(err, db.ErrTodoNotFound) {
				return "It was already gone.", nil
			}
			return "", fmt.Errorf("the to-do could not be deleted, nothing changed: %w", err)
		}
		return fmt.Sprintf("Deleted %s %q.", target.id, target.title), nil
	}

	var deleted []string
	var stopped error
	alreadyGone := 0
	for _, target := range b.targets {
		err := remove(ctx, target.id)
		if errors.Is(err, db.ErrTodoNotFound) {
			alreadyGone++
			continue
		}
		item := fmt.Sprintf("%s %q", target.id, textfmt.Clip(textfmt.OneLine(target.title), 64))
		if err != nil {
			stopped = fmt.Errorf("could not delete %s: %w", item, err)
			break
		}
		deleted = append(deleted, "- "+item)
	}
	result := fmt.Sprintf("Deleted %d of %d to-dos.", len(deleted), len(b.targets))
	if alreadyGone > 0 {
		result += fmt.Sprintf(" Already gone: %d.", alreadyGone)
	}
	if len(deleted) > 0 {
		result += "\n" + strings.Join(deleted, "\n")
	}
	if stopped != nil {
		return "", fmt.Errorf("%s\nBatch stopped: %w", result, stopped)
	}
	return result, nil
}
