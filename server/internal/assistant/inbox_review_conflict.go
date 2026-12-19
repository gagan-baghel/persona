package assistant

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxcontext"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// publishReviewConflict supplements missing forge notifications, without a second
// poller or delivery path. Each URL/head has its own durable receipt; recovery or
// another task observing the same head never creates another notification.
func (s *Service) publishReviewConflict(ctx context.Context, todoID string, status TodoPRStatus) error {
	if !reviewConflictPublishable(status) {
		return nil
	}
	t, ok := s.todoNow(todoID)
	if !ok || !taskOpen(t) {
		return nil
	}
	excluded, err := s.stagePRExclusions(ctx, todoID)
	if err != nil || excluded[normalizePRKey(status.URL)] {
		return err
	}
	if !slices.ContainsFunc(append([]string{t.PRURL}, t.PRs...), func(u string) bool { return normalizePRKey(u) == normalizePRKey(status.URL) }) { // its own PR alone
		return nil
	}
	identity, link, err := repository.ParseTaskLink(status.URL)
	if err != nil || link.Kind != "pull_request" {
		return nil
	}
	at := status.CheckedAt
	if at.IsZero() {
		at = time.Now().UTC()
	}
	thing := inboxcontext.ReviewConflict(s.lang(ctx), link.CanonicalURL, identity.Path, status.Title, status.HeadOID, status.BaseOID, at)
	_, err = s.publishSyntheticInbox(ctx, identity.Provider, "review_conflict", link.CanonicalURL+"\n"+status.HeadOID, thing)
	return err
}

func (s *Service) publishDeploymentSkip(ctx context.Context, f assistantwire.DeploymentFailure, now time.Time) (string, error) {
	identityKey, thing, err := inboxcontext.DeploymentSkip(f, now, s.lang(ctx))
	if err != nil {
		return "", err
	}
	added, err := s.publishSyntheticInbox(ctx, inboxPostSource, inboxcontext.DeploymentSkipKind, identityKey, thing)
	if err != nil {
		return "", err
	}
	if added {
		return "inbox_recorded", nil
	}
	return "inbox_duplicate", nil
}

func (s *Service) publishSyntheticInbox(ctx context.Context, source, kind, identity string, thing connector.InboxThing) (bool, error) {
	if err := s.inboxReady(ctx); err != nil {
		return false, err
	}
	b := &s.inbox
	b.running.Lock()
	defer b.running.Unlock()
	key := fmt.Sprintf("inbox.%s.%x", kind, sha256.Sum256([]byte(identity)))
	st := s.store()
	if st == nil {
		return false, fmt.Errorf("synthetic Inbox item requires persistent storage")
	}
	var receipt time.Time
	if _, err := st.Setting(ctx, key, &receipt); err != nil {
		return false, err
	}
	forward := s.inboxTodoForwardOn(ctx)
	if !receipt.IsZero() {
		if forward {
			s.forwardInboxSoon(ctx)
		}
		return false, nil
	}
	b.srcMu.RLock()
	name := b.names[source]
	b.srcMu.RUnlock()
	syncExtRuleVis(ctx, s)
	b.mu.Lock()
	b.externalCapture = s.externalInboxDB() != nil
	b.batch = newInboxBatch()
	// This hub-generated, already-tiered activity is admitted immediately even
	// when the forge connector is an extension. Never strand it in batch.items.
	b.batch.only = map[string]bool{}
	changed := b.applyConnector(source, name, []connector.InboxThing{thing}, thing.At)
	// Keep the ordinary mute and rollback rules, scoped to this new activity.
	for _, it := range changed {
		b.batch.only[it.ID] = true
	}
	changed = append(changed, b.roundMuted(b.applyMutes(thing.At, b.batch.only))...)
	b.mu.Unlock()
	// Resolve scoped-source admission just like an ordinary collection. Until
	// this finishes, externalChecking deliberately excludes legacy forwarding.
	s.prepareExternalInbox(ctx, changed)
	b.mu.Lock()
	b.settleRound()
	writes := b.roundSaved(changed)
	b.batch = nil
	b.mu.Unlock()
	if failed := s.saveInboxUndo(ctx, changed, s.undoWrites(writes, "synthetic Inbox item")); len(failed) != 0 {
		return false, fmt.Errorf("synthetic Inbox item could not be saved")
	}
	s.observeCriterionInboxEvents(ctx, changed)
	if err := st.PutSetting(ctx, key, thing.At); err != nil {
		return false, err
	}
	s.logf("inbox: synthesized %s %s item=%s forwarding=%t", kind, thing.URL, connectorInboxItemID(source, thing.Thread, thing.Last), forward)
	if forward {
		s.forwardInboxSoon(ctx)
	}
	return true, nil
}

func reviewConflictPublishable(status TodoPRStatus) bool {
	return status.Own && status.State == "open" && status.Conflicts && status.HeadOID != "" && status.BaseOID != ""
}
