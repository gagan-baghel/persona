package settings

import (
	"errors"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ChangeSet describes one edit against the freshly read profile. The zero
// value keeps the existing writer's policy for edits without a plan.
type ChangeSet struct {
	menu               MenuChanges
	planned, migration bool
}

// ApplyMenu opts a menu-only edit into conditional persistence. Check the
// expectation even when the saved value would stay the same.
func (c *ChangeSet) ApplyMenu(labs *assistantwire.UILabs, intent MenuIntent) error {
	plan, err := PlanMenu(labs.MainContextMenu, intent)
	if err != nil {
		return err
	}
	plan.Apply(labs)
	c.menu, c.planned = plan.Changes(), true
	return nil
}

// RequireMigration keeps the first pin migration in the same write, even
// when the user's choice is unchanged.
func (c *ChangeSet) RequireMigration() { c.migration = true }

func (c ChangeSet) noOp() bool { return c.planned && !c.menu.SavedChanged() && !c.migration }

// CommitResult reports only confirmed effects. A migration alone has no
// menu effects. On error the zero result authorizes no success actions.
type CommitResult struct {
	menu           MenuChanges
	noOp, collided bool
}

func (r CommitResult) NoOp() bool        { return r.noOp }
func (r CommitResult) Menu() MenuChanges { return r.menu }
func (r CommitResult) Unpair() bool      { return r.collided }

// ErrCommitUnknown leaves the audit attempt awaiting confirmation. Never
// replay the edit or record a final outcome from this error.
var ErrCommitUnknown = errors.New("profile commit outcome unknown")
