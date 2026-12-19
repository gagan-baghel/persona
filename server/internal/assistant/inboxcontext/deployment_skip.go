package inboxcontext

import (
	"crypto/sha256"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/update"
)

const DeploymentSkipKind = "deployment_skip"

// DeploymentSkip builds a stable Inbox activity from a local source disposition.
func DeploymentSkip(f assistantwire.DeploymentFailure, now time.Time, lang i18n.Lang) (string, connector.InboxThing, error) {
	e := f.Skip
	if e == nil {
		return "", connector.InboxThing{}, fmt.Errorf("missing deployment skip report")
	}
	identity, link, err := repository.ParseTaskLink(e.CanonicalURL)
	at, timeErr := time.Parse(time.RFC3339, e.ObservedAt)
	if err != nil || identity.Provider != "github" || link.Kind != "pull_request" || !update.IsFullCommitSHA(e.Head) ||
		timeErr != nil || at.After(now.Add(time.Minute)) || f.Batch == "" || len(f.Batch) > 200 ||
		f.Log == "" || len(f.Log) > 2000 || len(e.Files) > 50 || len(e.Blockers) > 50 ||
		len(strings.Join(e.Files, ""))+len(strings.Join(e.Blockers, "")) > 4000 {
		return "", connector.InboxThing{}, fmt.Errorf("invalid deployment skip report")
	}
	var reason string
	switch e.Reason {
	case assistantwire.DeploymentMainConflict:
		reason = i18n.T(lang, "assistant-review_conflict.deploy_main")
	case assistantwire.DeploymentBatchConflict:
		reason = i18n.T(lang, "assistant-review_conflict.deploy_batch")
	case assistantwire.DeploymentStackDependency:
		reason = i18n.T(lang, "assistant-review_conflict.deploy_dependency")
	case assistantwire.DeploymentCombinedBuild:
		reason = i18n.T(lang, "assistant-review_conflict.deploy_build")
	default:
		return "", connector.InboxThing{}, fmt.Errorf("unknown deployment skip reason")
	}
	head := strings.ToLower(e.Head)
	identityKey := link.CanonicalURL + "\n" + head + "\n" + string(e.Reason)
	eventID := fmt.Sprintf("%x", sha256.Sum256([]byte(identityKey)))
	title := i18n.T(lang, "assistant-review_conflict.deploy_title", i18n.Args{"number": link.Number})
	body := i18n.T(lang, "assistant-review_conflict.deploy_body", i18n.Args{
		"url": link.CanonicalURL, "head": head, "reason": reason,
		"files": strings.Join(e.Files, ", "), "blockers": strings.Join(e.Blockers, ", "),
		"batch": textfmt.OneLine(f.Batch), "log": textfmt.OneLine(f.Log),
	})
	thing := connector.InboxThing{
		Thread: DeploymentSkipKind + ":" + eventID, Kind: DeploymentSkipKind,
		Title: title, Sender: i18n.T(lang, "assistant-review_conflict.deploy_sender"),
		Preview: reason, Context: body, At: at, Last: eventID, URL: link.CanonicalURL,
		HeadOID: connectorwire.ConnectorCommitOID(head), ThreadState: "open", Tier: connector.TierAction, Why: reason,
	}
	return identityKey, thing, nil
}

// DeploymentWaitMatches tests the exact normalized repository link, head, and
// observation time before an Inbox event is allowed to end a wait.
func DeploymentWaitMatches(eventPR, wantedPR, head, commit string, observed, parked time.Time) bool {
	return eventPR != "" && eventPR == wantedPR && strings.EqualFold(head, commit) && !observed.Before(parked)
}

// MatchOwnerAuthor compares a source sender to the owner's normalized reply identities.
func MatchOwnerAuthor(owner string, ownEmails []string, mailAccount string) func(string) bool {
	ownNames := map[string]bool{}
	ownEmailSet := map[string]bool{}
	addOwn := func(raw string) {
		norm := normalizeAuthorIdentity(raw)
		if norm == "" {
			return
		}
		if strings.Contains(norm, "@") {
			ownEmailSet[norm] = true
		} else {
			ownNames[norm] = true
		}
	}
	addOwn(owner)
	for _, em := range ownEmails {
		addOwn(em)
	}
	if strings.Contains(mailAccount, "@") {
		addOwn(mailAccount)
	}
	if len(ownNames) == 0 && len(ownEmailSet) == 0 {
		return func(string) bool { return false }
	}

	return func(raw string) bool {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return false
		}
		if addr, err := mail.ParseAddress(raw); err == nil {
			if em := normalizeAuthorIdentity(addr.Address); em != "" && ownEmailSet[em] {
				return true
			}
			if name := normalizeAuthorIdentity(addr.Name); name != "" && ownNames[name] {
				return true
			}
		}
		norm := normalizeAuthorIdentity(raw)
		if norm == "" {
			return false
		}
		if strings.Contains(norm, "@") {
			return ownEmailSet[norm]
		}
		return ownNames[norm]
	}
}

func normalizeAuthorIdentity(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "@")
	s = strings.Trim(s, `"'<>`)
	return strings.ToLower(strings.TrimSpace(s))
}
