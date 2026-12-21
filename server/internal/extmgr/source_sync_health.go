package extmgr

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	sdk "github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/mailwire"
)

const mailSyncHealthKey = "source_sync_health.v1.mail"

type mailSyncHealth map[connectorwire.SyncStage]map[connectorwire.SyncSubject]connectorwire.SyncHealth

type mailSyncState struct {
	Outages           map[connectorwire.SyncSubject]time.Time `json:"outages,omitempty"`
	InboxBlockedSince map[connectorwire.SyncSubject]time.Time `json:"inbox_blocked_since,omitempty"`
	ListedAt          time.Time                               `json:"listed_at,omitzero"`
	Accounts          []connectorwire.SyncSubject             `json:"accounts,omitempty"`
	Stages            mailSyncHealth                          `json:"stages"`
}

type mailSyncRound struct {
	inboxBlockedSince map[connectorwire.SyncSubject]time.Time
	at                time.Time
	interval          time.Duration
	reads             map[connectorwire.SyncStage]map[connectorwire.SyncSubject]connectorwire.SyncReadCode
	accounts          []connectorwire.SyncSubject // nil until discovery completes
}

func (h *Manager) sourceHealthTime() time.Time {
	if h.sourceSyncNow != nil {
		return h.sourceSyncNow().UTC()
	}
	return time.Now().UTC()
}

func (h *Manager) startMailSync(interval time.Duration) mailSyncRound {
	return mailSyncRound{at: h.sourceHealthTime(), interval: interval, reads: make(map[connectorwire.SyncStage]map[connectorwire.SyncSubject]connectorwire.SyncReadCode)}
}

// note keeps at most one outcome per account and stage per poll. An unreadable folder
// still counts when another folder was read, and confirmed login refusal takes precedence.
func (r *mailSyncRound) note(stage connectorwire.SyncStage, account mailwire.MailAccountID, code connectorwire.SyncReadCode) {
	if r.reads[stage] == nil {
		r.reads[stage] = make(map[connectorwire.SyncSubject]connectorwire.SyncReadCode)
	}
	subject := connectorwire.SyncSubject(account)
	if r.reads[stage][subject] == "" || code == connectorwire.SyncReadLoginRefused {
		r.reads[stage][subject] = code
	}
}

func (r *mailSyncRound) listed(accounts []mailwire.MailAccount) {
	r.accounts = make([]connectorwire.SyncSubject, 0, len(accounts))
	for _, account := range accounts {
		r.accounts = append(r.accounts, connectorwire.SyncSubject(account.ID))
	}
}

func (h *Manager) saveMailSync(ctx context.Context, round mailSyncRound) mailSyncHealth {
	store, ok := h.store.(connectorSettingsStore)
	if !ok || ctx.Err() != nil || len(round.reads) == 0 {
		return nil
	}
	var state mailSyncState
	_, err := store.UpdateSetting(ctx, mailSyncHealthKey, func(raw json.RawMessage) (json.RawMessage, error) {
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &state); err != nil {
				return nil, err
			}
		}
		before := groupMailIncidents(h.mailIncidents(state))
		if state.Stages == nil {
			state.Stages = make(mailSyncHealth)
		}
		if round.accounts != nil && round.at.After(state.ListedAt) {
			state.ListedAt, state.Accounts = round.at, round.accounts
			for stage, records := range state.Stages {
				for subject, previous := range records {
					if subject != "" && !slices.Contains(state.Accounts, subject) && !previous.LastAttemptAt.After(round.at) {
						delete(records, subject)
						if stage == connectorwire.SyncInboxAccount {
							delete(state.InboxBlockedSince, subject)
						}
					}
				}
			}
		}
		for stage, reads := range round.reads {
			if state.Stages[stage] == nil {
				state.Stages[stage] = make(map[connectorwire.SyncSubject]connectorwire.SyncHealth)
			}
			for subject, code := range reads {
				if subject != "" && round.at.Before(state.ListedAt) && !slices.Contains(state.Accounts, subject) {
					continue // a newer inventory excluded this account
				}
				current := state.Stages[stage][subject]
				current.Stage, current.Subject = stage, subject
				if stage == connectorwire.SyncInboxAccount && round.at.After(current.LastAttemptAt) {
					blocked, observed := round.inboxBlockedSince[subject]
					if code == connectorwire.SyncReadLoginRefused {
						blocked, observed = round.at, true // confirmed refusal also covers a body read
					}
					if observed {
						if state.InboxBlockedSince == nil {
							state.InboxBlockedSince = make(map[connectorwire.SyncSubject]time.Time)
						}
						if blocked.IsZero() || state.InboxBlockedSince[subject].IsZero() {
							state.InboxBlockedSince[subject] = blocked
						}
					}
				}
				state.Stages[stage][subject] = current.Observe(round.at, round.interval, code)
			}
		}
		// Clear the previous group starts from the new observations. Carry them
		// over only when the before and after projections both have a failure.
		state.Outages = nil
		committedAt := h.sourceHealthTime() // another stage can finish while this round is running
		for subject, after := range groupMailIncidents(h.mailIncidents(state)) {
			if start := connectorwire.SyncOutageStart(before[subject], after, committedAt); !start.IsZero() {
				if state.Outages == nil {
					state.Outages = make(map[connectorwire.SyncSubject]time.Time)
				}
				state.Outages[subject] = start
			}
		}
		return json.Marshal(state)
	})
	if err != nil {
		h.logf("mail sync: could not save source health")
		return nil
	}
	return state.Stages
}

func (h *Manager) mailSync(ctx context.Context) mailSyncHealth {
	var state mailSyncState
	if h.store != nil {
		if _, err := h.store.Setting(ctx, mailSyncHealthKey, &state); err != nil {
			h.logf("mail sync: could not read source health")
			return nil
		}
	}
	return state.Stages
}

func (h *Manager) projectMailSync(health mailSyncHealth, enabled bool, inbox, archive *bool) []connectorwire.SyncHealth {
	enabled = enabled && !h.inboxVisibilityBlocksSource("mail")
	return health.project(h.sourceHealthTime(), enabled && inbox != nil && *inbox, enabled && archive != nil && *archive && !h.kbOff() && !h.kbReadOnly())
}

func (h *Manager) projectConnectorSync(id string, health []connectorwire.SyncHealth, inbox, archive *bool) []connectorwire.SyncHealth {
	if h.inboxVisibilityBlocksSource(id) || (inbox == nil && archive != nil && (!*archive || h.kbOff() || h.kbReadOnly())) {
		health = slices.Clone(health)
		for i, record := range health {
			health[i] = record.Disabled()
		}
	}
	return health
}

func (h mailSyncHealth) project(at time.Time, inbox, archive bool) []connectorwire.SyncHealth {
	var out []connectorwire.SyncHealth
	for stage, records := range h {
		interval := inboxMailPoll
		switch stage {
		case connectorwire.SyncInboxAccounts, connectorwire.SyncInboxAccount, connectorwire.SyncInboxFolders,
			connectorwire.SyncInboxSummaries, connectorwire.SyncInboxBody:
			if !inbox {
				out = append(out, (connectorwire.SyncHealth{Stage: stage}).Disabled())
				continue
			}
		case connectorwire.SyncArchiveAccounts, connectorwire.SyncArchiveAccount, connectorwire.SyncArchiveFolders, connectorwire.SyncArchiveSummaries,
			connectorwire.SyncArchiveGap, connectorwire.SyncArchiveBody:
			interval = kbMailPoll
			if !archive {
				out = append(out, (connectorwire.SyncHealth{Stage: stage}).Disabled())
				continue
			}
		default:
			continue
		}
		for _, record := range records {
			out = append(out, record.WithElapsed(at, interval))
		}
	}
	slices.SortFunc(out, func(a, b connectorwire.SyncHealth) int {
		return cmp.Or(cmp.Compare(a.Stage, b.Stage), cmp.Compare(a.Subject, b.Subject))
	})
	return out
}

func confirmedMailReadError(err error) connectorwire.SyncReadCode {
	if err == nil {
		return ""
	}
	if errors.Is(err, mailwire.ErrLoginRefused) {
		return connectorwire.SyncReadLoginRefused
	}
	return connectorwire.SyncReadCode(mailReadErrorOf(err))
}

func mailReadNotice(record connectorwire.SyncHealth) assistantwire.MailReadNotice {
	switch {
	case record.Failures == 0:
		return ""
	case record.Sustained:
		return assistantwire.MailReadVisible
	default:
		return assistantwire.MailReadPending
	}
}

// An explicit login refusal is account-wide, even if it is first encountered while reading a body.
func (r *mailSyncRound) noteBody(stage, accountStage connectorwire.SyncStage, id mailwire.MailAccountID, body *mailwire.MailMessage, err error) {
	if errors.Is(err, mailwire.ErrLoginRefused) {
		r.note(accountStage, id, connectorwire.SyncReadLoginRefused)
	}
	var code connectorwire.SyncReadCode
	if err != nil || body == nil || body.BodyDegraded {
		code = connectorwire.SyncReadBodyUnavailable
	}
	r.note(stage, id, code)
}

func (r *mailSyncRound) code(stage connectorwire.SyncStage, id mailwire.MailAccountID) connectorwire.SyncReadCode {
	return r.reads[stage][connectorwire.SyncSubject(id)]
}

func groupMailIncidents(incidents []connectorwire.SyncIncident) map[connectorwire.SyncSubject][]connectorwire.SyncIncident {
	groups := make(map[connectorwire.SyncSubject][]connectorwire.SyncIncident)
	for _, incident := range incidents {
		groups[incident.Health.Subject] = append(groups[incident.Health.Subject], incident)
	}
	return groups
}

// kbMailPoll is how often the knowledge base asks mail for changes (its manifest's Poll).
const kbMailPoll = 6 * time.Minute

type mailArchiveReadError connectorwire.SyncReadCode

func (e mailArchiveReadError) Error() string { return "mail archive read: " + string(e) }

func (c hostedMail) Changes(ctx context.Context, cursor string, limit int) ([]connector.ChatBatch, string, bool, error) {
	round := c.h.startMailSync(kbMailPoll)
	var out struct {
		serve.ChangesResult
		Accounts []mailwire.MailAccountID
		Notes    []sdk.SyncNote
		Failure  connectorwire.SyncReadCode
	}
	if err := c.Invoke(ctx, "archive.changes", wire.ConnectorChangesParams{Cursor: cursor, Limit: limit}, &out); err != nil {
		return nil, cursor, false, err
	}
	err := c.h.recordArchive(ctx, round, out.Accounts, out.Notes, out.Failure)
	return out.Batches, out.Next, out.More, err
}

func (h *Manager) recordArchive(ctx context.Context, round mailSyncRound, accounts []mailwire.MailAccountID, notes []sdk.SyncNote, failure connectorwire.SyncReadCode) error {
	for _, n := range notes {
		if n.Stage == string(connectorwire.SyncArchiveAccounts) && n.Code == "" {
			round.accounts = make([]connectorwire.SyncSubject, len(accounts))
			for i, id := range accounts {
				round.accounts[i] = connectorwire.SyncSubject(id)
			}
		}
		round.note(connectorwire.SyncStage(n.Stage), n.Account, connectorwire.SyncReadCode(n.Code))
	}
	h.saveMailSync(ctx, round)
	if failure != "" {
		return mailArchiveReadError(failure)
	}
	return nil
}
