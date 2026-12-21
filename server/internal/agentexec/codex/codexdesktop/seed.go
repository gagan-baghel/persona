package codexdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/agentexec/codex"
)

// SeedCall runs a metadata request on the initialized seed connection.
type SeedCall = func(method string, params, result any) error

// CheckSeedEffort validates an explicit pair before thread/start.
// The settings RPC accepts arbitrary effort strings. Ask the very same server
// that will create the thread, including hidden models and subsequent pages.
func CheckSeedEffort(ctx context.Context, call SeedCall, model, effort string) error {
	if model == "" || effort == "" {
		return nil
	}
	models, err := codex.ReadModels(ctx, func(_ context.Context, method string, params, result any) error {
		return call(method, params, result)
	})
	if err != nil {
		return fmt.Errorf("read Codex Desktop models: %w", err)
	}
	if !slices.Contains(models[model].Levels(), effort) {
		return fmt.Errorf("Codex Desktop model %q does not advertise reasoning effort %q", model, effort)
	}
	return nil
}

func updateCodexSeed(call SeedCall, thread, model, effort string) error {
	settings := struct {
		Effort   string `json:"effort,omitempty"`
		Model    string `json:"model,omitempty"`
		ThreadID string `json:"threadId"`
	}{effort, model, thread}
	return call("thread/settings/update", settings, nil)
}

// FinishSeed names a new thread and applies its optional settings.
func FinishSeed(call SeedCall, thread, title, model, effort string) error {
	params := struct {
		Name     string `json:"name"`
		ThreadID string `json:"threadId"`
	}{title, thread}
	if err := call("thread/name/set", params, nil); err != nil {
		if model != "" || effort != "" {
			// Naming normally materializes a new thread. Ask for its history
			// before this server exits so a retry can still find it.
			_ = call("thread/read", seedThreadParams{ThreadID: thread, IncludeTurns: true}, nil)
		}
		return err
	}
	if model == "" && effort == "" {
		return nil
	}
	return updateCodexSeed(call, thread, model, effort)
}

type seedThreadParams struct {
	IncludeTurns bool   `json:"includeTurns,omitempty"`
	ThreadID     string `json:"threadId"`
}

// RecoverSeed only writes to the original empty thread. A resume may reveal
// newer history or a submission queued since the first inspection.
func RecoverSeed(ctx context.Context, call SeedCall, thread, originator, model, effort string) error {
	if err := CheckSeedEffort(ctx, call, model, effort); err != nil {
		return err
	}
	if err := checkEmptyQueue(call, thread); err != nil {
		return err
	}
	// A fresh server cannot update an unloaded thread. Check the identity
	// and empty history before and after loading it. Never start a turn.
	for _, method := range []string{"thread/read", "thread/resume"} {
		params := seedThreadParams{ThreadID: thread, IncludeTurns: method == "thread/read"}
		var result struct {
			Thread struct {
				ID, Originator string
				Turns          []json.RawMessage
			}
		}
		if err := call(method, params, &result); err != nil {
			return err
		}
		t := result.Thread
		if t.ID != thread || t.Originator != originator || t.Turns == nil || len(t.Turns) != 0 {
			return errors.New("cannot confirm an empty Persona-created Codex Desktop thread")
		}
	}
	if err := checkEmptyQueue(call, thread); err != nil {
		return err
	}
	return updateCodexSeed(call, thread, model, effort)
}

func checkEmptyQueue(call SeedCall, thread string) error {
	var queue struct {
		Data       []json.RawMessage
		NextCursor string
	}
	if err := call("thread/queue/list", queueListParams{ThreadID: thread}, &queue); err != nil {
		return err
	}
	if queue.Data == nil || len(queue.Data) != 0 || queue.NextCursor != "" {
		return errors.New("cannot change settings on a queued Codex Desktop thread")
	}
	return nil
}
