package pageroutine

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/views"
	"github.com/nwverse/persona/server/internal/db"
)

type writablePage struct {
	routines *Component
	store    views.PageStore
	page     *db.AssistantPageRow
	granter  string
}

func (c *Component) WritablePage(ctx context.Context, machine, session, id string, create bool) (schedule.RoutinePage, error) {
	view := c.host.Views()
	caller, err := view.PageCallerOf(ctx, machine, session, false)
	if err != nil {
		return nil, err
	}
	store, _ := view.PageStore()
	page, err := view.WritablePage(ctx, store, caller, id)
	if err != nil {
		return nil, err
	}
	if create && page.RoutineID != "" {
		return nil, alreadyBound(page.ID, page.RoutineID)
	}
	return &writablePage{c, store, page, views.PageConversationGranter(caller)}, nil
}

func alreadyBound(pageID, routineID string) error {
	return fmt.Errorf("page_has_routine: page %s already has routine %s; pass id=%q to edit it instead", pageID, routineID, routineID)
}

func (target *writablePage) ID() string  { return target.page.ID }
func (target *writablePage) Draft() bool { return target.page.Status == db.AssistantPageDraft }

func (target *writablePage) Current(ctx context.Context, routineID string) bool {
	page, err := target.store.AssistantPage(ctx, target.page.ID)
	return err == nil && page.Status == target.page.Status && page.RoutineID == routineID
}

func (target *writablePage) Bind(ctx context.Context, routineID string, at time.Time, arm bool) (draft, armed bool, err error) {
	page, _, err := target.store.BindAssistantPageRoutineWithGrant(ctx, target.page.ID, routineID, at, target.granter)
	if err != nil {
		var already *db.AssistantPageRoutineBoundError
		if errors.As(err, &already) {
			return false, false, alreadyBound(target.page.ID, already.RoutineID)
		}
		return false, false, views.PageWriteError(err)
	}
	if page.Status == db.AssistantPageDraft {
		if full, err := target.store.AssistantPage(ctx, page.ID); err == nil {
			target.routines.host.Views().RedrawPageOffer(ctx, full, nil)
		}
		return true, false, nil
	}
	if arm {
		if granted, err := target.store.HasAssistantPageDataGrant(ctx, page.ID, db.AssistantPageGrantRoutine, routineID); err == nil && granted {
			target.routines.Arm(ctx, page.ID, routineID, at)
			armed = true
		}
	}
	target.routines.host.Views().PageChanged(page.ID, views.PageContent)
	return false, armed, nil
}

func (target *writablePage) Edited(ctx context.Context) {
	target.routines.edited(ctx, target.page)
}

func (c *Component) Refresh(ctx context.Context, id string) {
	if store, ok := c.host.Views().PageStore(); ok {
		if page, err := store.AssistantPage(ctx, id); err == nil {
			c.edited(ctx, page)
		}
	}
}

func (c *Component) edited(ctx context.Context, page *db.AssistantPageRow) {
	if page.Status == db.AssistantPageDraft {
		c.host.Views().RedrawPageOffer(ctx, page, nil)
	} else {
		c.host.Views().PageChanged(page.ID, views.PageContent)
	}
}

func (c *Component) StatusChanged(id string) { c.host.Views().PageChanged(id, views.PageStatus) }
