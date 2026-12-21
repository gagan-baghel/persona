package devices

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantshare"
	"github.com/nwverse/persona/server/internal/conversationlog/logread"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// ErrAssistantConversationNotFound reports that the requested assistant conversation
// does not exist or has been deleted.
var ErrAssistantConversationNotFound = errors.New("assistant conversation not found")

// assistantConversationSnapshot holds the authoritative Manager ledger inputs for one
// assistant conversation prior to structural projection.
type assistantConversationSnapshot struct {
	Input            assistantshare.ConversationInput
	ConversationRole string
	Title            string
	SwitchInProgress bool
	Deleted          bool
}

type assistantShareSnapshot struct {
	TargetKind       string
	Machine          string
	Session          string
	ConversationRole string
	Title            string
	// AgentLabel is the frozen assistant display name this prospective snapshot will
	// stamp on the sealed share. Empty on snapshots stored before the field; readers
	// fall back to assistantShareAgentLabel.
	AgentLabel              string
	Owner                   db.SessionShareOwnership
	Authority               devicewire.AssistantShareAuthority
	Version                 string
	Expires                 time.Time
	EmptyAfterFilter        bool
	AutomatedSummaryWarning bool
	Frontier                assistantshare.Frontier
	Messages                []devicewire.ShareProjectionMessage
	Omitted                 int
	Omissions               []string
	OmissionCounts          map[string]int
}

type assistantSharePreview struct {
	TargetKind string
	Snapshot   assistantShareSnapshot
	Policy     sharePolicy
	Messages   []devicewire.ShareProjectionMessage
	Version    string
	Expires    time.Time
	Insecure   bool
	// AgentLabel is the name the preview response reports. It is carried before the
	// version hash so an update preview of a renamed frozen share keeps that name.
	AgentLabel string
}

// assistantShareLabel falls back to the product brand for old snapshots/sealed shares
// that predate the frozen agent_label field.
func assistantShareLabel(label string) string {
	if strings.TrimSpace(label) != "" {
		return label
	}
	return assistantShareAgentLabel
}

func assistantShareActor(c devicewire.Caller) string {
	return "assistant:" + shareActor(c)
}

func (d *Devices) managerIDForSharing() string {
	if d.opts.ManagerID != "" {
		return d.opts.ManagerID
	}
	return "assistant"
}

func (d *Devices) requireAssistantAuthority(ctx context.Context) (devicewire.AssistantShareAuthority, error) {
	c := devicewire.CallerOf(ctx)
	a := devicewire.AssistantShareAuthorityOf(ctx)
	if a.Issuer == "" || a.Manager == "" || a.OwnerSubject == "" || a.BindingRevision < 1 {
		return devicewire.AssistantShareAuthority{}, shareFail("manager_owner_unbound")
	}
	if string(a.Issuer) != c.Issuer || string(a.Manager) != d.managerIDForSharing() {
		return devicewire.AssistantShareAuthority{}, shareFail("authority_unavailable")
	}
	if string(a.OwnerSubject) != c.OwnerSubject {
		return devicewire.AssistantShareAuthority{}, shareMissing()
	}
	return a, nil
}

func assistantShareOwnerMatches(c devicewire.Caller, row db.ShareRow, s sealedShare) bool {
	return c.Kind == devicewire.CallerKindDevice &&
		c.Issuer != "" && c.OwnerSubject != "" &&
		row.Issuer == c.Issuer && row.Subject == c.OwnerSubject &&
		s.Owner.Issuer == c.Issuer && s.Owner.Subject == c.OwnerSubject
}

// LoadAssistantSegmentsFromDB reads active post-clear segments and owner-typed text
// receipts for an assistant conversation directly from Postgres.
func LoadAssistantSegmentsFromDB(ctx context.Context, database *db.DB, machine, session string, lc *db.LogicalConversation) ([]assistantshare.SegmentInput, map[string]string, error) {
	receipts := map[string]string{}
	addReceipts := func(m, sid string) error {
		rows, err := database.AssistantShareReceipts(ctx, m, sid)
		if err != nil {
			return err
		}
		for _, r := range rows {
			if r.ClientMsgID != "" {
				if _, exists := receipts[r.ClientMsgID]; !exists {
					receipts[r.ClientMsgID] = r.OwnerTypedText
				}
			}
			if r.ItemID != "" {
				if _, exists := receipts[r.ItemID]; !exists {
					receipts[r.ItemID] = r.OwnerTypedText
				}
			}
		}
		return nil
	}
	if err := addReceipts(machine, session); err != nil {
		return nil, nil, err
	}

	buildSeg := func(ordinal int, segID, segMachine, segSession, expectedHistory string, seqOffset int, frozenEnd *int, retired bool) (assistantshare.SegmentInput, error) {
		if segMachine != machine || segSession != session {
			if err := addReceipts(segMachine, segSession); err != nil {
				return assistantshare.SegmentInput{}, err
			}
		}
		h, err := database.ConversationHistory(ctx, segMachine, segSession)
		if err != nil {
			return assistantshare.SegmentInput{}, err
		}
		sourceHistory := expectedHistory
		targetEnd := 0
		coverageComplete := false
		if h != nil && h.History != "" {
			if sourceHistory == "" {
				sourceHistory = h.History
			}
			histMatch := expectedHistory == "" || h.History == expectedHistory
			if retired && frozenEnd != nil {
				targetEnd = *frozenEnd
				coverageComplete = histMatch && (targetEnd == 0 || logread.Covers(h.Coverage, 0, targetEnd))
			} else if h.TailSeq != nil {
				targetEnd = *h.TailSeq
				coverageComplete = histMatch && (targetEnd == 0 || logread.Covers(h.Coverage, 0, targetEnd))
			}
		}
		var ledgerItems []assistantshare.LedgerItem
		if coverageComplete && targetEnd > 0 {
			rows, err := database.ConversationItemsForShare(ctx, segMachine, segSession, h.History, 0, targetEnd)
			if errors.Is(err, db.ErrConversationHistoryChanged) {
				coverageComplete = false
			} else if err != nil {
				return assistantshare.SegmentInput{}, err
			} else {
				ledgerItems = make([]assistantshare.LedgerItem, 0, len(rows))
				for _, row := range rows {
					ledgerItems = append(ledgerItems, assistantshare.NewLedgerItem(
						row.ItemID, row.Seq, row.Position, row.Complete, row.SourceBytes, row.RawPayload, row.Item,
					))
				}
			}
		}
		return assistantshare.NewSegmentInput(
			ordinal, segID, segMachine, segSession, sourceHistory, seqOffset, targetEnd, frozenEnd, coverageComplete, ledgerItems,
		), nil
	}

	if lc != nil {
		segs := make([]assistantshare.SegmentInput, 0, len(lc.Segments))
		for _, seg := range lc.Segments {
			if seg.State != "active" && seg.State != "retired" {
				continue
			}
			if lc.ClearFloorOrdinal > 0 && seg.Ordinal < lc.ClearFloorOrdinal {
				continue
			}
			in, err := buildSeg(seg.Ordinal, seg.ID, seg.MachineID, seg.SessionID, seg.SourceHistory, seg.Offset, seg.FrozenEnd, seg.State == "retired")
			if err != nil {
				return nil, nil, err
			}
			segs = append(segs, in)
		}
		return segs, receipts, nil
	}

	seg, err := buildSeg(1, "legacy", machine, session, "", 0, nil, false)
	if err != nil {
		return nil, nil, err
	}
	return []assistantshare.SegmentInput{seg}, receipts, nil
}

func (d *Devices) loadAssistantConversation(ctx context.Context, machine, session string) (assistantConversationSnapshot, error) {
	if d.opts.assistantShareLoader != nil {
		return d.opts.assistantShareLoader(ctx, machine, session)
	}
	return d.loadAssistantConversationFromDB(ctx, machine, session)
}

func (d *Devices) loadAssistantConversationFromDB(ctx context.Context, machine, session string) (assistantConversationSnapshot, error) {
	database := d.shareDB()
	if database == nil {
		return assistantConversationSnapshot{}, shareFail("authority_unavailable")
	}
	deleted, err := database.ConversationDeletedID(ctx, session)
	if err != nil {
		return assistantConversationSnapshot{}, err
	}
	if deleted {
		return assistantConversationSnapshot{Deleted: true}, ErrAssistantConversationNotFound
	}
	lc, err := database.LogicalConversation(ctx, machine, session)
	if err != nil {
		return assistantConversationSnapshot{}, err
	}
	if lc != nil && lc.Deleted {
		return assistantConversationSnapshot{Deleted: true}, ErrAssistantConversationNotFound
	}
	var asstCfg struct {
		Main                 string   `json:"main"`
		BackgroundSupervisor string   `json:"background_supervisor"`
		Leaders              []string `json:"leaders"`
	}
	_, _ = database.Setting(ctx, "assistant.settings", &asstCfg)

	live, listed := d.Session(machine, session)
	if lc == nil {
		if listed && !d.isAssistantSession(machine, session) && asstCfg.Main != session {
			return assistantConversationSnapshot{}, ErrAssistantConversationNotFound
		}
		if d.opts.SyncAssistantHistory != nil {
			d.opts.SyncAssistantHistory(ctx, machine, session)
		}
		h, err := database.ConversationHistory(ctx, machine, session)
		if err != nil {
			return assistantConversationSnapshot{}, err
		}
		if h == nil && !listed {
			return assistantConversationSnapshot{}, ErrAssistantConversationNotFound
		}
	} else {
		if active, ok := lc.Active(); ok {
			if d.opts.SyncAssistantHistory != nil {
				d.opts.SyncAssistantHistory(ctx, active.MachineID, active.SessionID)
			}
			if activeLive, ok := d.Session(active.MachineID, active.SessionID); ok {
				live, listed = activeLive, true
			}
		}
		if reloaded, err := database.LogicalConversation(ctx, machine, session); err == nil && reloaded != nil {
			lc = reloaded
		}
	}
	segs, receipts, err := LoadAssistantSegmentsFromDB(ctx, database, machine, session, lc)
	if err != nil {
		return assistantConversationSnapshot{}, err
	}
	space := ""
	if spaces, err := database.ConversationSpaces(ctx, []string{session}); err == nil {
		space = spaces[session]
	}
	if listed {
		liveSpace := live.Space
		if liveSpace == "" {
			liveSpace = identity.SpaceOf(live.Cwd)
		}
		if liveSpace == "" {
			liveSpace = identity.SpaceAt(live.Cwd)
		}
		if liveSpace != "" && (space == "" || liveSpace == assistantshare.SpaceHealth) {
			space = liveSpace
		}
	}

	var archivedMap map[string]json.RawMessage
	_, _ = database.Setting(ctx, "assistant.archived", &archivedMap)
	archived := len(archivedMap[session]) > 0

	var originsMap map[string]struct {
		Origin string `json:"origin"`
	}
	_, _ = database.Setting(ctx, "assistant.origins", &originsMap)
	origin := originsMap[session].Origin
	if origin == "" && listed {
		origin = live.Origin
	}
	if origin == "" {
		origin = "user"
	}
	role := origin
	switch {
	case asstCfg.Main == session:
		role = "main"
	case asstCfg.BackgroundSupervisor == session:
		role = "background_supervisor"
	case slices.Contains(asstCfg.Leaders, session):
		role = "direction"
	case role == "" || role == "user":
		role = "ordinary"
	}

	var titlesMap map[string]struct {
		Title string `json:"title"`
	}
	_, _ = database.Setting(ctx, "assistant.titles", &titlesMap)
	title := titlesMap[session].Title
	if title == "" && listed {
		title = live.Title
	}

	var epoch int64
	clearFloor := 0
	switchInProgress := false
	if lc != nil {
		epoch = lc.Epoch
		clearFloor = lc.ClearFloorOrdinal
		switchInProgress = lc.Switch != nil && lc.Switch.Phase != "active"
	}
	activeTurnClosed := true
	if listed && live.Status == proto.StatusWorking {
		activeTurnClosed = false
	}
	if origLive, ok := d.Session(machine, session); ok && origLive.Status == proto.StatusWorking {
		activeTurnClosed = false
	}
	input := assistantshare.NewConversationInput(machine, session).
		WithSpace(space).
		WithOrigin(origin).
		WithLogicalState(epoch, clearFloor, switchInProgress, archived, activeTurnClosed).
		WithReceipts(receipts).
		WithSegments(segs...)
	return assistantConversationSnapshot{
		Input:            input,
		ConversationRole: role,
		Title:            title,
		SwitchInProgress: switchInProgress,
	}, nil
}

func (d *Devices) projectAssistantConversation(ctx context.Context, machine, session string, previous *assistantshare.Frontier) (assistantConversationSnapshot, assistantshare.Result, error) {
	snap, err := d.loadAssistantConversation(ctx, machine, session)
	if err != nil {
		if errors.Is(err, ErrAssistantConversationNotFound) {
			return snap, assistantshare.Result{}, shareMissing()
		}
		return snap, assistantshare.Result{}, err
	}
	if snap.Deleted {
		return snap, assistantshare.Result{}, shareMissing()
	}
	if previous == nil && snap.SwitchInProgress {
		return snap, assistantshare.Result{}, shareFail(assistantshare.ReasonSourceIncomplete)
	}
	res := assistantshare.Project(snap.Input, previous)
	return snap, res, nil
}

func (d *Devices) newAssistantSnapshot(ctx context.Context, machine, session string) (assistantShareSnapshot, error) {
	auth, err := d.requireAssistantAuthority(ctx)
	if err != nil {
		return assistantShareSnapshot{}, err
	}
	c := devicewire.CallerOf(ctx)
	conv, proj, err := d.projectAssistantConversation(ctx, machine, session, nil)
	if err != nil {
		return assistantShareSnapshot{}, err
	}
	if !proj.Complete() {
		reason := proj.Reason()
		if reason == "" {
			reason = assistantshare.ReasonSourceIncomplete
		}
		return assistantShareSnapshot{}, shareFail(reason)
	}
	msgs := append([]devicewire.ShareProjectionMessage(nil), proj.Messages()...)
	for i := range msgs {
		msgs[i].Message.ID = devicewire.PublicShareMessageID(rand.Text())
	}
	fitAssistantShareWork(msgs)
	omissions := proj.Omissions()
	if omissions == nil {
		omissions = []string{}
	}
	omissionCounts := proj.OmissionCounts()
	if omissionCounts == nil {
		omissionCounts = map[string]int{}
	}
	s := assistantShareSnapshot{
		TargetKind:              db.ShareTargetAssistant,
		Machine:                 machine,
		Session:                 session,
		ConversationRole:        conv.ConversationRole,
		Title:                   conv.Title,
		AgentLabel:              assistantShareAgentLabel,
		Owner:                   db.SessionShareOwnership{Machine: machine, SessionID: session, Issuer: c.Issuer, Subject: c.OwnerSubject},
		Authority:               auth,
		Expires:                 time.Now().UTC().Add(5 * time.Minute),
		EmptyAfterFilter:        proj.EmptyAfterFilter(),
		AutomatedSummaryWarning: proj.AutomatedSummaryWarning(),
		Frontier:                proj.Frontier(),
		Messages:                msgs,
		Omitted:                 proj.Omitted(),
		Omissions:               omissions,
		OmissionCounts:          omissionCounts,
	}
	s.Version = shareValueHash(s)
	return s, nil
}

func (d *Devices) assistantShareCatalog(w http.ResponseWriter, r *http.Request) error {
	actor := assistantShareActor(devicewire.CallerOf(r.Context()))
	id := r.URL.Query().Get("snapshot_id")
	var snap assistantShareSnapshot
	if id == "" {
		if r.URL.Query().Get("cursor") != "" {
			return shareFault{400, "invalid_request"}
		}
		auth, authErr := d.requireAssistantAuthority(r.Context())
		if authErr != nil {
			var f shareFault
			if errors.As(authErr, &f) && f.status == http.StatusNotFound {
				return authErr
			}
			reason := "manager_owner_unbound"
			if errors.As(authErr, &f) {
				reason = f.code
			}
			return shareEncode(w, shareCatalogDeniedResponse{
				CanShare:         false,
				Reason:           reason,
				CanIncludeFuture: false,
				Messages:         []struct{}{},
			})
		}
		var err error
		snap, err = d.newAssistantSnapshot(r.Context(), r.PathValue("mid"), r.PathValue("sid"))
		if err != nil {
			var f shareFault
			if errors.As(err, &f) && f.status == http.StatusNotFound {
				return err
			}
			reason := "authority_unavailable"
			if errors.As(err, &f) {
				reason = f.code
			}
			shareReportAssistant(w, auth)
			return shareEncode(w, shareCatalogDeniedResponse{
				CanShare:         false,
				Reason:           reason,
				CanIncludeFuture: false,
				Messages:         []struct{}{},
			})
		}
		id = rand.Text()
	}
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		if snap.Version == "" {
			if err := t.Object(id, "snapshot", actor, &snap); err != nil || snap.TargetKind != db.ShareTargetAssistant {
				return shareFail("snapshot_changed")
			}
		} else if err := t.PutObject(id, "snapshot", actor, snap.Expires, snap); err != nil {
			return err
		}
		if snap.Machine != r.PathValue("mid") || snap.Session != r.PathValue("sid") || !ownerMatches(devicewire.CallerOf(r.Context()), snap.Owner) {
			return shareMissing()
		}
		auth, err := d.requireAssistantAuthority(r.Context())
		if err != nil {
			return err
		}
		insecure, transportWarning := d.shareTransportInfo(r)
		if snap.EmptyAfterFilter || len(snap.Messages) == 0 {
			body = map[string]any{
				"can_share":                       false,
				"reason":                          assistantshare.ReasonEmptyAfterFilter,
				"can_include_future":              false,
				"snapshot_id":                     id,
				"snapshot_version":                snap.Version,
				"expires_at":                      snap.Expires,
				"complete":                        true,
				"total_messages":                  0,
				"omitted_messages":                snap.Omitted,
				"omissions":                       snap.Omissions,
				"omission_counts":                 snap.OmissionCounts,
				"automated_summary_warning":       snap.AutomatedSummaryWarning,
				"requires_insecure_transport_ack": insecure,
				"transport_warning":               transportWarning,
				"messages":                        []map[string]any{},
				"next_cursor":                     nil,
			}
			shareReportAssistant(w, auth)
			return nil
		}
		page, next, err := sharePage(t, r, actor, id, snap.Version, sharePublic(snap.Messages, false, id))
		if err != nil {
			return err
		}
		byPublic := map[string]string{}
		for _, m := range snap.Messages {
			byPublic[shareHash([]byte(id + "/" + string(m.Message.ID)))[:32]] = string(m.Message.ID)
		}
		items := make([]map[string]any, 0, len(page))
		for _, m := range page {
			items = append(items, map[string]any{"message_id": byPublic[string(m.ID)], "role": m.Role, "text": m.Text, "selectable": true})
		}
		firstAt, lastAt, recent := shareMessageSummary(snap.Messages)
		body = map[string]any{
			"can_share":                       true,
			"reason":                          nil,
			"can_include_future":              true,
			"snapshot_id":                     id,
			"snapshot_version":                snap.Version,
			"expires_at":                      snap.Expires,
			"complete":                        true,
			"total_messages":                  len(snap.Messages),
			"omitted_messages":                snap.Omitted,
			"omissions":                       snap.Omissions,
			"omission_counts":                 snap.OmissionCounts,
			"first_message_at":                firstAt,
			"last_message_at":                 lastAt,
			"recent_messages":                 recent,
			"agent_label":                     assistantShareLabel(snap.AgentLabel),
			"automated_summary_warning":       snap.AutomatedSummaryWarning,
			"requires_insecure_transport_ack": insecure,
			"transport_warning":               transportWarning,
			"messages":                        items,
			"next_cursor":                     next,
		}
		shareReportAssistant(w, auth)
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) prepareAssistantPreview(ctx context.Context, t *db.ShareTx, p sharePolicy, machine, session string) (assistantSharePreview, bool, error) {
	auth, err := d.requireAssistantAuthority(ctx)
	if err != nil {
		return assistantSharePreview{}, false, err
	}
	actor := assistantShareActor(devicewire.CallerOf(ctx))
	var sealed *sealedShare
	// The preview must report the same frozen assistant name as the sealed share and
	// public header. An update reusing the sealed content starts from its stored
	// AgentLabel (old empty values fall back to the brand); a replacement snapshot
	// below may override it with that prospective snapshot's label.
	agentLabel := assistantShareAgentLabel
	if p.Operation == "update" {
		row, s, err := d.manageAssistantShare(ctx, t, p.ShareID)
		if err != nil {
			return assistantSharePreview{}, false, err
		}
		if row.Machine != machine || row.Session != session {
			return assistantSharePreview{}, false, shareMissing()
		}
		sealed = &s
		agentLabel = assistantShareLabel(s.AgentLabel)
	}

	// Handle empty-after-filter preview gracefully so the owner sees what was hidden and why nothing can be created.
	if p.Operation == "create" && p.SnapshotID != "" && p.SnapshotVersion != "" && p.Selection != nil {
		var checkSnap assistantShareSnapshot
		if err := t.Object(p.SnapshotID, "snapshot", actor, &checkSnap); err == nil && checkSnap.TargetKind == db.ShareTargetAssistant &&
			checkSnap.Version == p.SnapshotVersion && checkSnap.Machine == machine && checkSnap.Session == session &&
			ownerMatches(devicewire.CallerOf(ctx), checkSnap.Owner) && (checkSnap.EmptyAfterFilter || len(checkSnap.Messages) == 0) {
			origin, handle := d.sharingOrigin()
			insecure := origin != "" && len(handle) == 16 && strings.HasPrefix(origin, "http://")
			return assistantSharePreview{
				TargetKind: db.ShareTargetAssistant,
				Snapshot:   checkSnap,
				Policy:     p,
				Messages:   []devicewire.ShareProjectionMessage{},
				Expires:    time.Now().UTC().Add(5 * time.Minute),
				Insecure:   insecure,
				AgentLabel: assistantShareLabel(checkSnap.AgentLabel),
			}, true, nil
		}
	}

	p, err = targetPolicy(p, sealed)
	if err != nil {
		return assistantSharePreview{}, false, err
	}
	var snap assistantShareSnapshot
	var messages []devicewire.ShareProjectionMessage
	if p.SnapshotID != "" {
		if err := t.Object(p.SnapshotID, "snapshot", actor, &snap); err != nil || snap.TargetKind != db.ShareTargetAssistant {
			return assistantSharePreview{}, false, shareFail("snapshot_changed")
		}
		if snap.Version != p.SnapshotVersion || snap.Machine != machine || snap.Session != session {
			return assistantSharePreview{}, false, shareFail("snapshot_changed")
		}
		if !ownerMatches(devicewire.CallerOf(ctx), snap.Owner) {
			return assistantSharePreview{}, false, shareMissing()
		}
		if snap.AgentLabel != "" {
			agentLabel = assistantShareLabel(snap.AgentLabel)
		}
		if snap.EmptyAfterFilter || len(snap.Messages) == 0 {
			return assistantSharePreview{
				TargetKind: db.ShareTargetAssistant,
				Snapshot:   snap,
				Policy:     p,
				Messages:   []devicewire.ShareProjectionMessage{},
				Expires:    time.Now().UTC().Add(5 * time.Minute),
				AgentLabel: agentLabel,
			}, true, nil
		}
		messages, err = selectShare(snap.Messages, *p.Selection)
		if err != nil {
			return assistantSharePreview{}, false, err
		}
	} else {
		snap = assistantShareSnapshot{
			TargetKind:       db.ShareTargetAssistant,
			Machine:          machine,
			Session:          session,
			ConversationRole: sealed.ConversationRole,
			Title:            sealed.ConversationTitle,
			AgentLabel:       agentLabel,
			Owner:            sealed.Owner,
			Authority:        auth,
			Omissions:        []string{},
			OmissionCounts:   map[string]int{},
		}
		messages = append([]devicewire.ShareProjectionMessage(nil), sealed.Messages...)
	}
	origin, handle := d.sharingOrigin()
	if origin == "" || len(handle) != 16 {
		return assistantSharePreview{}, false, shareFail("public_origin_unavailable")
	}
	snap.Authority = auth
	v := assistantSharePreview{
		TargetKind: db.ShareTargetAssistant,
		Snapshot:   snap,
		Policy:     p,
		Messages:   messages,
		Expires:    time.Now().UTC().Add(5 * time.Minute),
		Insecure:   strings.HasPrefix(origin, "http://"),
		AgentLabel: agentLabel,
	}
	v.Version = shareValueHash(v)
	return v, false, nil
}

func assistantPreviewResponse(t *db.ShareTx, r *http.Request, actor, id string, v assistantSharePreview, empty bool) (any, error) {
	omissions := v.Snapshot.Omissions
	if omissions == nil {
		omissions = []string{}
	}
	omissionCounts := v.Snapshot.OmissionCounts
	if omissionCounts == nil {
		omissionCounts = map[string]int{}
	}
	var warning any
	if v.Insecure {
		warning = i18n.T(i18n.FromRequest(r).Or(i18n.En), "sharing.insecure_transport_warning")
	}
	if empty {
		return map[string]any{
			"preview_id":                      "",
			"can_create":                      false,
			"reason":                          assistantshare.ReasonEmptyAfterFilter,
			"expires_at":                      v.Expires,
			"policy_version":                  sharePolicyVersion,
			"selected_count":                  0,
			"omitted_count":                   v.Snapshot.Omitted,
			"omissions":                       omissions,
			"omission_counts":                 omissionCounts,
			"automated_summary_warning":       v.Snapshot.AutomatedSummaryWarning,
			"agent_label":                     assistantShareLabel(v.AgentLabel),
			"messages":                        []devicewire.PublicShareMessage{},
			"next_cursor":                     nil,
			"transport_warning":               warning,
			"requires_insecure_transport_ack": v.Insecure,
		}, nil
	}
	page, next, err := sharePage(t, r, actor, id, v.Version, sharePublic(v.Messages, v.Policy.Tools != nil && *v.Policy.Tools, id))
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"preview_id":                      id,
		"can_create":                      true,
		"reason":                          nil,
		"expires_at":                      v.Expires,
		"policy_version":                  sharePolicyVersion,
		"selected_count":                  len(v.Messages),
		"omitted_count":                   v.Snapshot.Omitted,
		"omissions":                       omissions,
		"omission_counts":                 omissionCounts,
		"automated_summary_warning":       v.Snapshot.AutomatedSummaryWarning,
		"agent_label":                     assistantShareLabel(v.AgentLabel),
		"messages":                        page,
		"next_cursor":                     next,
		"transport_warning":               warning,
		"requires_insecure_transport_ack": v.Insecure,
	}, nil
}

func (d *Devices) assistantSharePreviewCreate(w http.ResponseWriter, r *http.Request) error {
	var p sharePolicy
	if err := shareJSON(w, r, &p); err != nil {
		return err
	}
	id := rand.Text()
	actor := assistantShareActor(devicewire.CallerOf(r.Context()))
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		v, empty, err := d.prepareAssistantPreview(r.Context(), t, p, r.PathValue("mid"), r.PathValue("sid"))
		if err != nil {
			return err
		}
		if !empty {
			if err := t.PutObject(id, "preview", actor, v.Expires, v); err != nil {
				return err
			}
		} else {
			id = ""
		}
		body, err = assistantPreviewResponse(t, r, actor, id, v, empty)
		shareReportAssistant(w, v.Snapshot.Authority)
		return err
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) assistantSharePreviewRead(w http.ResponseWriter, r *http.Request) error {
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		auth, err := d.requireAssistantAuthority(r.Context())
		if err != nil {
			return err
		}
		actor := assistantShareActor(devicewire.CallerOf(r.Context()))
		id := r.PathValue("preview_id")
		var v assistantSharePreview
		if err := t.Object(id, "preview", actor, &v); err != nil || v.TargetKind != db.ShareTargetAssistant {
			return shareFail("preview_changed")
		}
		if v.Snapshot.Machine != r.PathValue("mid") || v.Snapshot.Session != r.PathValue("sid") {
			return shareMissing()
		}
		body, err = assistantPreviewResponse(t, r, actor, id, v, false)
		shareReportAssistant(w, auth)
		return err
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

// resolveAssistantShareForSave prepares the sealed message selection for
// assistant share creation or widening updates without requiring a prior
// preview or sensitive-content acknowledgement. Plain HTTP origins still
// enforce insecure_transport=true, and older clients that send preview_id
// keep their preview validation intact.
func (d *Devices) resolveAssistantShareForSave(ctx context.Context, t *db.ShareTx, ack shareAck, p sharePolicy, machine, session string) (assistantSharePreview, error) {
	origin, handle := d.sharingOrigin()
	if origin == "" || len(handle) != 16 {
		return assistantSharePreview{}, shareFail("public_origin_unavailable")
	}
	if strings.HasPrefix(origin, "http://") && !ack.Insecure {
		return assistantSharePreview{}, shareFail("insecure_transport_ack_required")
	}
	if ack.Preview != "" {
		var v assistantSharePreview
		if err := t.Object(ack.Preview, "preview", assistantShareActor(devicewire.CallerOf(ctx)), &v); err != nil || v.TargetKind != db.ShareTargetAssistant {
			return v, shareFail("preview_changed")
		}
		if v.Snapshot.Machine != machine || v.Snapshot.Session != session || shareValueHash(p) != shareValueHash(v.Policy) {
			return v, shareFail("preview_changed")
		}
		if len(v.Messages) == 0 {
			return v, shareFail(assistantshare.ReasonEmptyAfterFilter)
		}
		if _, err := d.requireAssistantAuthority(ctx); err != nil {
			return v, err
		}
		return v, nil
	}
	v, empty, err := d.prepareAssistantPreview(ctx, t, p, machine, session)
	if err != nil {
		return v, err
	}
	if empty || len(v.Messages) == 0 {
		return v, shareFail(assistantshare.ReasonEmptyAfterFilter)
	}
	return v, nil
}

// Work details (show_tools) never cost an assistant share the text it could carry without them. They may add up to
// assistantShareWorkBudget encoded bytes to a share's messages, but never take the messages past
// assistantShareMessagesBudget: a preview stores its snapshot's messages beside its selection under the 16 MiB object
// limit, so messages of about half of that are what text alone could always reach.
const (
	assistantShareWorkBudget     = 4 << 20
	assistantShareMessagesBudget = 7 << 20
)

// fitAssistantShareWork drops the work details of the oldest messages first until msgs fit the budgets above; the
// text of every message stays.
func fitAssistantShareWork(msgs []devicewire.ShareProjectionMessage) {
	total, work := 0, 0
	sizes := make([]int, len(msgs))
	for i, m := range msgs {
		raw, _ := json.Marshal(m)
		total += len(raw) + 1
		if len(m.Message.Execution) > 0 {
			exec, _ := json.Marshal(m.Message.Execution)
			sizes[i] = len(exec) + len(`,"execution":`)
			work += sizes[i]
		}
	}
	text := total - work
	budget := min(text+assistantShareWorkBudget, max(text, assistantShareMessagesBudget))
	for i := 0; i < len(msgs) && total > budget; i++ {
		if sizes[i] > 0 {
			msgs[i].Message.Execution = nil
			total -= sizes[i]
		}
	}
}

func applyAssistantShareFuture(s *sealedShare, proj assistantshare.Result) {
	f := proj.Frontier()
	s.AssistantFrontier = &f
	s.AssistantWindowSeq = f.WindowLogicalSeq()
	if s.Excluded == nil {
		s.Excluded = map[string]bool{}
	}
	for _, m := range proj.Messages() {
		s.Excluded[m.Identity] = true
	}
	for id := range f.FirstSeen() {
		s.Excluded[id] = true
	}
	s.Meta.Publication = "live"
	s.Meta.Pause = nil
}

func (d *Devices) assistantShareCreate(w http.ResponseWriter, r *http.Request) error {
	var req shareCreateRequest
	if err := shareJSON(w, r, &req); err != nil {
		return err
	}
	if !shareRequestUUID(req.RequestID) {
		return shareFault{400, "invalid_request"}
	}
	openAt, err := parseShareOpenAt(req.OpenAt, false)
	if err != nil {
		return err
	}
	auth, err := d.requireAssistantAuthority(r.Context())
	if err != nil {
		return err
	}
	c := devicewire.CallerOf(r.Context())
	actor := assistantShareActor(c)
	digest := shareValueHash(req)

	// Capture fresh future frontier outside the share transaction if include_future is requested.
	var futureProj *assistantshare.Result
	if req.Future {
		var replay *sealedShare
		if err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
			var err error
			replay, err = shareCreationReplay(r.Context(), t, actor, req.RequestID, digest)
			if err != nil || replay != nil {
				return err
			}
			p, err := targetPolicy(sharePolicy{
				Operation: "create", SnapshotID: req.SnapshotID, SnapshotVersion: req.SnapshotVersion,
				Selection: &req.Selection, Future: &req.Future, Tools: &req.Tools, Days: req.Days,
			}, nil)
			if err != nil {
				return err
			}
			_, err = d.resolveAssistantShareForSave(r.Context(), t, req.Ack, p, req.Machine, req.Session)
			return err
		}); err != nil {
			return err
		}
		if replay != nil {
			shareReportAssistant(w, auth)
			w.WriteHeader(http.StatusConflict)
			return shareEncode(w, map[string]any{"code": "creation_already_committed", "share": replay.Meta})
		}
		_, proj, err := d.projectAssistantConversation(r.Context(), req.Machine, req.Session, nil)
		if err != nil {
			return err
		}
		if !proj.Complete() {
			return shareFail(proj.Reason())
		}
		futureProj = &proj
	}

	var body any
	status := http.StatusCreated
	err = d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		if replay, err := shareCreationReplay(r.Context(), t, actor, req.RequestID, digest); err != nil {
			return err
		} else if replay != nil {
			status = http.StatusConflict
			body = map[string]any{"code": "creation_already_committed", "share": replay.Meta}
			shareReportAssistant(w, auth)
			return nil
		}
		p, err := targetPolicy(sharePolicy{
			Operation: "create", SnapshotID: req.SnapshotID, SnapshotVersion: req.SnapshotVersion,
			Selection: &req.Selection, Future: &req.Future, Tools: &req.Tools, Days: req.Days,
		}, nil)
		if err != nil {
			return err
		}
		v, err := d.resolveAssistantShareForSave(r.Context(), t, req.Ack, p, req.Machine, req.Session)
		if err != nil {
			return err
		}
		if len(v.Messages) == 0 {
			return shareFail(assistantshare.ReasonEmptyAfterFilter)
		}
		retained, active, err := t.ShareCounts(c.Issuer, c.OwnerSubject, time.Now())
		if err != nil {
			return err
		}
		if active >= 20 || retained >= 1000 {
			return shareFail("share_limit")
		}
		origin, handle := d.sharingOrigin()
		if origin == "" || len(handle) != 16 {
			return shareFail("public_origin_unavailable")
		}
		now := time.Now().UTC()
		authCopy := auth
		f := v.Snapshot.Frontier
		title := sanitizeShareText(req.Title, 200)
		if title == "" {
			title = sanitizeShareText(v.Snapshot.Title, 200)
		}
		var model string
		if sess, ok := d.Session(req.Machine, req.Session); ok {
			model = sessionShareModel(sess)
		}
		s := sealedShare{
			TargetKind:         db.ShareTargetAssistant,
			ConversationRole:   v.Snapshot.ConversationRole,
			ConversationTitle:  title,
			AgentLabel:         assistantShareAgentLabel,
			Model:              model,
			Owner:              db.SessionShareOwnership{Machine: req.Machine, SessionID: req.Session, Issuer: c.Issuer, Subject: c.OwnerSubject},
			AssistantAuthority: &authCopy,
			Selection:          req.Selection,
			Messages:           append([]devicewire.ShareProjectionMessage(nil), v.Messages...),
			AssistantFrontier:  &f,
			Excluded:           map[string]bool{},
		}
		s.Meta = shareMetadata{
			ID: rand.Text(), Title: title, OpenAt: openAt, Revision: 1, ContentVersion: 1,
			Future: req.Future, Tools: req.Tools,
			Created: now, Updated: now, Expires: now.Add(time.Duration(p.Days) * 24 * time.Hour),
			Status: "active", Publication: "frozen",
		}
		s.Meta.Selection.Mode = req.Selection.Mode
		s.Meta.Selection.Count = len(s.Messages)
		if req.Future {
			if futureProj == nil {
				return shareFail("snapshot_changed")
			}
			applyAssistantShareFuture(&s, *futureProj)
		}
		token, err := d.mintShareToken(handle)
		if err != nil {
			return err
		}
		sealedToken, err := d.sealShareToken(token)
		if err != nil {
			return err
		}
		for i := range s.Messages {
			s.Messages[i].Message.ID = devicewire.PublicShareMessageID(rand.Text())
		}
		row := db.ShareRow{
			ID:          s.Meta.ID,
			Issuer:      c.Issuer,
			Subject:     c.OwnerSubject,
			Machine:     req.Machine,
			Session:     req.Session,
			Hash:        shareHash([]byte(token)),
			TokenSealed: sealedToken,
			TargetKind:  db.ShareTargetAssistant,
			Active:      true,
		}
		if err := saveSealed(t, row, s); err != nil {
			return err
		}
		if err := t.PutCreation(actor, req.RequestID, digest, s.Meta.ID); err != nil {
			return err
		}
		publicURL := origin + "/share/" + token
		metaOut := s.Meta
		metaOut.PublicURL = publicURL
		body = map[string]any{"share": metaOut, "public_url": publicURL}
		shareReportAssistant(w, authCopy)
		return nil
	})
	if err != nil {
		return err
	}
	w.WriteHeader(status)
	return shareEncode(w, body)
}

func (d *Devices) manageAssistantShare(ctx context.Context, t *db.ShareTx, id string) (db.ShareRow, sealedShare, error) {
	row, s, err := loadSealed(t, id)
	if err != nil {
		return row, s, err
	}
	if row.TargetKind != db.ShareTargetAssistant && s.TargetKind != db.ShareTargetAssistant {
		return row, s, shareMissing()
	}
	if !assistantShareOwnerMatches(devicewire.CallerOf(ctx), row, s) {
		return row, s, shareMissing()
	}
	return row, s, nil
}

func (d *Devices) assistantShareList(w http.ResponseWriter, r *http.Request) error {
	c := devicewire.CallerOf(r.Context())
	if auth := devicewire.AssistantShareAuthorityOf(r.Context()); auth.OwnerSubject != "" && string(auth.OwnerSubject) != c.OwnerSubject {
		return shareMissing()
	}
	items := []shareMetadata{}
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		rows, err := t.ShareHeaders(c.Issuer, c.OwnerSubject)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.TargetKind != db.ShareTargetAssistant {
				continue
			}
			if m := r.URL.Query().Get("machine"); m != "" && row.Machine != m {
				continue
			}
			if sid := r.URL.Query().Get("session_id"); sid != "" && row.Session != sid {
				continue
			}
			var s sealedShareHeader
			if err := json.Unmarshal(row.Header, &s); err != nil {
				return err
			}
			if s.Meta.ID != row.ID || s.Owner.Issuer != c.Issuer || s.Owner.Subject != c.OwnerSubject {
				continue
			}
			if s.Meta.Status == "active" && !s.Meta.Expires.After(time.Now()) {
				s.Meta.Status = "expired"
				s.Meta.Publication = "frozen"
			}
			s.Meta.OpenAt = normalizeShareOpenAt(s.Meta.OpenAt)
			items = append(items, d.withOwnerURL(row, s.Meta))
		}
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, map[string]any{"shares": items})
}

func (d *Devices) assistantShareGet(w http.ResponseWriter, r *http.Request) error {
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		row, s, err := d.manageAssistantShare(r.Context(), t, r.PathValue("share_id"))
		if err != nil {
			return err
		}
		var reason any
		canWiden := s.Meta.Status == "active"
		if _, err := d.requireAssistantAuthority(r.Context()); err != nil {
			canWiden = false
			var f shareFault
			if errors.As(err, &f) {
				reason = f.code
			} else {
				reason = "manager_owner_unbound"
			}
		}
		insecure, transportWarning := d.shareTransportInfo(r)
		body = map[string]any{
			"share":                           d.withOwnerURL(row, s.Meta),
			"can_widen":                       canWiden,
			"reason":                          reason,
			"requires_insecure_transport_ack": insecure,
			"transport_warning":               transportWarning,
		}
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) assistantShareMessages(w http.ResponseWriter, r *http.Request) error {
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		_, s, err := d.manageAssistantShare(r.Context(), t, r.PathValue("share_id"))
		if err != nil {
			return err
		}
		page, next, err := sharePage(t, r, assistantShareActor(devicewire.CallerOf(r.Context())), s.Meta.ID, shareVersion(s), sharePublic(s.Messages, s.Meta.Tools, "editor:"+s.Meta.ID))
		if err != nil {
			return err
		}
		body = map[string]any{"revision": s.Meta.Revision, "content_version": s.Meta.ContentVersion, "messages": page, "next_cursor": next, "agent_label": s.AgentLabel}
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) assistantSharePatch(w http.ResponseWriter, r *http.Request) error {
	var req sharePatchRequest
	if err := shareJSON(w, r, &req); err != nil {
		return err
	}
	if len(req.Remove) > 1000 || (req.Selection != nil && req.Remove != nil) {
		return shareFault{400, "invalid_selection"}
	}
	var nextOpenAt string
	if req.OpenAt != nil {
		var err error
		nextOpenAt, err = parseShareOpenAt(*req.OpenAt, true)
		if err != nil {
			return err
		}
	}
	var futureMachine, futureSession string
	var futureProj *assistantshare.Result
	if req.Future != nil && *req.Future {
		needsFrontier := false
		if err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
			row, s, err := d.manageAssistantShare(r.Context(), t, r.PathValue("share_id"))
			if err != nil {
				return err
			}
			if s.Meta.Status != "active" {
				return shareMissing()
			}
			if req.Revision != s.Meta.Revision || (req.ContentVersion != 0 && req.ContentVersion != s.Meta.ContentVersion) {
				return shareFail("revision_conflict")
			}
			needsFrontier = !s.Meta.Future || s.Meta.Publication == "paused"
			if !needsFrontier {
				return nil
			}
			if _, err := d.requireAssistantAuthority(r.Context()); err != nil {
				return err
			}
			var ack shareAck
			if req.Ack != nil {
				ack = *req.Ack
			}
			contentVer := req.ContentVersion
			if contentVer == 0 && ack.Preview == "" {
				contentVer = s.Meta.ContentVersion
			}
			if contentVer != s.Meta.ContentVersion {
				return shareFail("revision_conflict")
			}
			p, err := targetPolicy(sharePolicy{
				Operation: "update", ShareID: s.Meta.ID, Revision: req.Revision, ContentVersion: contentVer,
				SnapshotID: req.SnapshotID, SnapshotVersion: req.SnapshotVersion,
				Selection: req.Selection, Future: req.Future, Tools: req.Tools, Expires: req.Expires,
			}, &s)
			if err != nil {
				return err
			}
			if _, err := d.resolveAssistantShareForSave(r.Context(), t, ack, p, row.Machine, row.Session); err != nil {
				return err
			}
			futureMachine, futureSession = row.Machine, row.Session
			return nil
		}); err != nil {
			return err
		}
		if needsFrontier {
			_, proj, err := d.projectAssistantConversation(r.Context(), futureMachine, futureSession, nil)
			if err != nil {
				return err
			}
			if !proj.Complete() {
				return shareFail(proj.Reason())
			}
			futureProj = &proj
		}
	}

	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		row, s, err := d.manageAssistantShare(r.Context(), t, r.PathValue("share_id"))
		if err != nil {
			return err
		}
		if s.Meta.Status != "active" {
			return shareMissing()
		}
		if req.Revision != s.Meta.Revision || (req.ContentVersion != 0 && req.ContentVersion != s.Meta.ContentVersion) {
			return shareFail("revision_conflict")
		}
		if (req.Selection == nil) != (req.SnapshotID == "") || (req.SnapshotID == "") != (req.SnapshotVersion == "") {
			return shareFault{400, "invalid_selection"}
		}
		if req.Expires != nil && (!req.Expires.After(time.Now()) || req.Expires.After(s.Meta.Created.Add(30*24*time.Hour))) {
			return shareFault{400, "invalid_expiry"}
		}
		widening := req.Selection != nil || (req.Tools != nil && *req.Tools && !s.Meta.Tools) || (req.Future != nil && *req.Future && (!s.Meta.Future || s.Meta.Publication == "paused")) || (req.Expires != nil && req.Expires.After(s.Meta.Expires))
		contentChanged := false
		var widenAuth devicewire.AssistantShareAuthority
		if widening {
			widenAuth, err = d.requireAssistantAuthority(r.Context())
			if err != nil {
				return err
			}
			var ack shareAck
			if req.Ack != nil {
				ack = *req.Ack
			}
			contentVer := req.ContentVersion
			if contentVer == 0 && ack.Preview == "" {
				contentVer = s.Meta.ContentVersion
			}
			if contentVer != s.Meta.ContentVersion {
				return shareFail("revision_conflict")
			}
			p, err := targetPolicy(sharePolicy{
				Operation: "update", ShareID: s.Meta.ID, Revision: req.Revision, ContentVersion: contentVer,
				SnapshotID: req.SnapshotID, SnapshotVersion: req.SnapshotVersion,
				Selection: req.Selection, Future: req.Future, Tools: req.Tools, Expires: req.Expires,
			}, &s)
			if err != nil {
				return err
			}
			v, err := d.resolveAssistantShareForSave(r.Context(), t, ack, p, row.Machine, row.Session)
			if err != nil {
				return err
			}
			if req.Selection != nil {
				s.Messages = append([]devicewire.ShareProjectionMessage(nil), v.Messages...)
				for i := range s.Messages {
					s.Messages[i].Message.ID = devicewire.PublicShareMessageID(rand.Text())
				}
				s.Selection = *req.Selection
				s.Meta.Selection.Mode = req.Selection.Mode
				contentChanged = true
			}
		}
		if len(req.Remove) > 0 {
			remove := map[string]bool{}
			for _, id := range req.Remove {
				if id == "" || remove[id] {
					return shareFault{400, "invalid_selection"}
				}
				remove[id] = true
			}
			kept := []devicewire.ShareProjectionMessage{}
			for _, m := range s.Messages {
				id := shareHash([]byte("editor:" + s.Meta.ID + "/" + string(m.Message.ID)))[:32]
				if remove[id] {
					delete(remove, id)
					if s.Excluded == nil {
						s.Excluded = map[string]bool{}
					}
					s.Excluded[m.Identity] = true
				} else {
					kept = append(kept, m)
				}
			}
			if len(remove) != 0 {
				return shareFault{400, "invalid_selection"}
			}
			s.Messages = kept
			contentChanged = true
		}
		if req.Expires != nil {
			s.Meta.Expires = *req.Expires
		}
		if req.OpenAt != nil {
			s.Meta.OpenAt = nextOpenAt
		}
		if req.Future != nil {
			reenable := *req.Future && (!s.Meta.Future || s.Meta.Publication == "paused")
			s.Meta.Future = *req.Future
			if reenable {
				if futureProj == nil {
					return shareFail("share_changed")
				}
				applyAssistantShareFuture(&s, *futureProj)
			} else if !*req.Future {
				s.Meta.Publication = "frozen"
				s.Meta.Pause = nil
			}
		}
		if req.Tools != nil {
			contentChanged = contentChanged || s.Meta.Tools != *req.Tools
			s.Meta.Tools = *req.Tools
		}
		s.Meta.Selection.Count = len(s.Messages)
		s.Meta.Revision++
		if contentChanged {
			s.Meta.ContentVersion++
		}
		s.Meta.Updated = time.Now().UTC()
		if err := saveSealed(t, row, s); err != nil {
			return err
		}
		if widening {
			shareReportAssistant(w, widenAuth)
		}
		body = map[string]any{"share": d.withOwnerURL(row, s.Meta)}
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) assistantShareIssueLink(w http.ResponseWriter, r *http.Request) error {
	if err := shareEmptyJSON(w, r); err != nil {
		return err
	}
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		row, s, err := d.manageAssistantShare(r.Context(), t, r.PathValue("share_id"))
		if err != nil {
			return err
		}
		if s.Meta.Status != "active" || !s.Meta.Expires.After(time.Now()) {
			return shareMissing()
		}
		auth, err := d.requireAssistantAuthority(r.Context())
		if err != nil {
			return err
		}
		if existingURL := d.recoverShareURL(row, s.Meta); existingURL != "" {
			metaOut := s.Meta
			metaOut.PublicURL = existingURL
			body = map[string]any{"share": metaOut, "public_url": existingURL, "preserved_previous": row.SecondaryHash != ""}
			shareReportAssistant(w, auth)
			return nil
		}
		if row.SecondaryHash != "" {
			return shareFail("share_link_unrecoverable")
		}
		origin, handle := d.sharingOrigin()
		if origin == "" || len(handle) != 16 {
			return shareFail("public_origin_unavailable")
		}
		token, err := d.mintShareToken(handle)
		if err != nil {
			return err
		}
		sealedToken, err := d.sealShareToken(token)
		if err != nil {
			return err
		}
		row.SecondaryHash = shareHash([]byte(token))
		row.TokenSealed = sealedToken
		if err := saveSealed(t, row, s); err != nil {
			return err
		}
		publicURL := origin + "/share/" + token
		metaOut := s.Meta
		metaOut.PublicURL = publicURL
		body = map[string]any{"share": metaOut, "public_url": publicURL, "preserved_previous": true}
		shareReportAssistant(w, auth)
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) assistantShareRevoke(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		Revision int64 `json:"expected_revision"`
	}
	if err := shareJSON(w, r, &req); err != nil {
		return err
	}
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		row, s, err := d.manageAssistantShare(r.Context(), t, r.PathValue("share_id"))
		if err != nil {
			return err
		}
		if req.Revision != s.Meta.Revision {
			return shareFail("revision_conflict")
		}
		if s.Meta.Status != "revoked" {
			s.Meta.Status = "revoked"
			s.Meta.Publication = "frozen"
			s.Meta.Future = false
			s.Meta.Pause = nil
			s.Meta.Revision++
			s.Meta.Updated = time.Now().UTC()
			if err := saveSealed(t, row, s); err != nil {
				return err
			}
		}
		body = map[string]any{"share_id": s.Meta.ID, "revision": s.Meta.Revision, "status": "revoked"}
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}

func (d *Devices) shareReadPublicAssistant(w http.ResponseWriter, r *http.Request, t *db.ShareTx, row db.ShareRow, s sealedShare, tokenHash string) (any, error) {
	if s.AssistantAuthority == nil || string(s.AssistantAuthority.Issuer) == "" || string(s.AssistantAuthority.OwnerSubject) == "" {
		return nil, shareMissing()
	}
	deleted, err := d.shareDB().ConversationDeletedID(r.Context(), row.Session)
	if err != nil || deleted {
		return nil, shareMissing()
	}
	auth := *s.AssistantAuthority
	if auth.Manager == "" {
		auth.Manager = devicewire.ManagerShareID(d.managerIDForSharing())
	}
	if auth.Issuer == "" {
		auth.Issuer = wireids.HubID(row.Issuer)
	}
	shareReportAssistant(w, auth)
	title, _, _, _ := sharePublicMetadata(s)
	if r.URL.Query().Get("meta") == "1" {
		return publicShareMetaResponse{Title: title}, nil
	}
	res, err := publicSharePage(t, r, "public:"+tokenHash, s.Meta.ID, s.Meta.Revision, s.Meta.ContentVersion, s.Meta.OpenAt, sharePublic(s.Messages, s.Meta.Tools, "public:"+s.Meta.ID))
	if err != nil {
		return nil, err
	}
	return buildPublicShareResponse(s, res, len(s.Messages)), nil
}

func (d *Devices) ingestAssistantShare(ctx context.Context, id string) error {
	var before sealedShare
	var rowMachine, rowSession string
	live := false
	if err := d.shareDB().ShareTransaction(ctx, func(t *db.ShareTx) error {
		row, s, err := loadSealed(t, id)
		if err != nil {
			return err
		}
		if s.Meta.Status != "active" || !s.Meta.Future || s.Meta.Publication != "live" {
			return nil
		}
		live = true
		before = s
		rowMachine, rowSession = row.Machine, row.Session
		return t.MarkIngested(id)
	}); err != nil || !live {
		return err
	}

	_, proj, projErr := d.projectAssistantConversation(ctx, rowMachine, rowSession, before.AssistantFrontier)
	if projErr == nil && !proj.Complete() && proj.Reason() == assistantshare.ReasonSwitchInProgress {
		// Segment switch in flight: leave live without pausing and retry on the next tick.
		return nil
	}

	return d.shareDB().ShareTransaction(ctx, func(t *db.ShareTx) error {
		row, s, lerr := loadSealed(t, id)
		if lerr != nil {
			return lerr
		}
		if s.Meta.Revision != before.Meta.Revision || s.Meta.ContentVersion != before.Meta.ContentVersion ||
			s.Meta.Status != "active" || !s.Meta.Future || s.Meta.Publication != "live" ||
			shareValueHash(s.AssistantFrontier) != shareValueHash(before.AssistantFrontier) {
			return nil
		}
		var f shareFault
		if projErr != nil && errors.As(projErr, &f) && f.status == http.StatusNotFound {
			s.Meta.Status = "revoked"
			s.Meta.Publication = "frozen"
			s.Meta.Future = false
			s.Meta.Pause = nil
			s.Meta.Revision++
			s.Meta.Updated = time.Now().UTC()
			return saveSealed(t, row, s)
		}
		pause := func(reason string) error {
			if err := json.Unmarshal(row.Body, &s); err != nil {
				return err
			}
			s.Meta.Publication = "paused"
			s.Meta.Pause = &reason
			s.Meta.ContentVersion++
			s.Meta.Updated = time.Now().UTC()
			return saveSealed(t, row, s)
		}
		if projErr != nil {
			reason := "authority_unavailable"
			if errors.As(projErr, &f) {
				reason = f.code
			}
			return pause(reason)
		}
		if !proj.Complete() {
			reason := proj.Reason()
			if reason == "" {
				reason = assistantshare.ReasonSourceIncomplete
			}
			return pause(reason)
		}

		known := map[string]bool{}
		for _, m := range s.Messages {
			known[m.Identity] = true
		}
		if s.Excluded == nil {
			s.Excluded = map[string]bool{}
		}
		changed := false
		for _, m := range proj.Messages() {
			if known[m.Identity] || s.Excluded[m.Identity] {
				continue
			}
			if m.FirstSeen <= s.AssistantWindowSeq {
				s.Excluded[m.Identity] = true
				continue
			}
			m.Message.ID = devicewire.PublicShareMessageID(rand.Text())
			s.Messages = append(s.Messages, m)
			known[m.Identity] = true
			changed = true
		}
		if changed {
			// New work details push out the oldest sealed ones (narrowing only), so text keeps its limits.
			fitAssistantShareWork(s.Messages)
		}
		nextFrontier := proj.Frontier()
		s.AssistantFrontier = &nextFrontier
		s.Meta.Selection.Count = len(s.Messages)
		if changed {
			s.Meta.ContentVersion++
			s.Meta.Updated = time.Now().UTC()
		}
		raw, _ := json.Marshal(s)
		if len(raw) > 16<<20 || len(s.Messages) > 10000 {
			return pause(assistantshare.ReasonSourceLimit)
		}
		return saveSealed(t, row, s)
	})
}

func (d *Devices) shareAdminRevoke(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		ExpectedRevision int64  `json:"expected_revision"`
		Reason           string `json:"reason"`
	}
	if err := shareJSON(w, r, &req); err != nil {
		return err
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || len(reason) > 1000 || req.ExpectedRevision < 1 {
		return shareFault{400, "invalid_request"}
	}
	c := devicewire.CallerOf(r.Context())
	var body any
	err := d.shareDB().ShareTransaction(r.Context(), func(t *db.ShareTx) error {
		row, s, err := loadSealed(t, r.PathValue("share_id"))
		if err != nil {
			return err
		}
		if row.Issuer != c.Issuer {
			return shareMissing()
		}
		if req.ExpectedRevision != s.Meta.Revision {
			return shareFail("revision_conflict")
		}
		if s.Meta.Status == "revoked" {
			return shareFail("share_changed")
		}
		targetKind := row.TargetKind
		if targetKind == "" {
			targetKind = s.TargetKind
		}
		if targetKind != db.ShareTargetAssistant {
			targetKind = db.ShareTargetAgent
		}
		s.Meta.Status = "revoked"
		s.Meta.Publication = "frozen"
		s.Meta.Future = false
		s.Meta.Pause = nil
		s.Meta.Revision++
		s.Meta.Updated = time.Now().UTC()
		if err := saveSealed(t, row, s); err != nil {
			return err
		}
		auditID, err := t.RecordShareRevocationAudit(c.Issuer, s.Meta.ID, targetKind, row.Subject, s.Meta.Revision, string(c.CredentialID), reason)
		if err != nil {
			return err
		}
		title := s.ConversationTitle
		if title == "" {
			if live, ok := d.Session(row.Machine, row.Session); ok {
				title = live.Title
			}
		}
		body = map[string]any{
			"share_id":      s.Meta.ID,
			"revision":      s.Meta.Revision,
			"status":        "revoked",
			"target_kind":   targetKind,
			"owner_subject": row.Subject,
			"machine_id":    row.Machine,
			"session_id":    row.Session,
			"session_title": title,
			"audit_id":      auditID,
		}
		return nil
	})
	if err != nil {
		return err
	}
	return shareEncode(w, body)
}
