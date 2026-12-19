package turnresume

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// AnswerAgainDeps is the node-root surface the ordinary empty-turn re-ask
// guard needs.
type AnswerAgainDeps interface {
	StopCause(id string) proto.StopCause
	ProcState(id string) (alive, toolsDisabled, busy bool)
	Transcript(id string) (*transcript.File, error)
	Refresh(id string, f *transcript.File) error
	Refusal(code, reason string) error
}

// AnswerAgainCurrent runs under the same typing lock as owner sends. It
// requires the settled process and transcript tail the manager inspected. A
// newer send, stopped process or turn that has resumed on its own makes the
// follow-up obsolete. An unchanged transcript whose process is gone needs a
// manual retry, unless the owner stopped it.
func AnswerAgainCurrent(_ context.Context, d AnswerAgainDeps, id, after string) error {
	if after == "" {
		return nil
	}
	changed := func() error { return d.Refusal(assistantwire.CodeAnswerAgainChanged, "the conversation moved on") }
	if cause := d.StopCause(id); cause == proto.StopUser || cause == proto.StopExit {
		return changed()
	}
	f, err := d.Transcript(id)
	if err != nil {
		return changed()
	}
	if err := d.Refresh(id, f); err != nil {
		return err
	}
	items, _, _ := f.Page(0, 1)
	if len(items) == 0 || items[len(items)-1].ID != after {
		return changed()
	}
	alive, _, busy := d.ProcState(id)
	if !alive {
		return errors.New("the conversation process is unavailable for a follow-up")
	}
	if busy {
		return changed()
	}
	return nil
}
