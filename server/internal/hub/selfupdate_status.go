package hub

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/update"
	installupgrade "github.com/nwverse/persona/server/internal/upgrade"
)

// setUpgradeStatusLocked publishes a snapshot from the installer for the current candidate or recovery.
// The caller holds u.mu and has checked that its source and operation are current. An empty snapshot
// clears the candidate while retaining the ordering cursor. It has no effect before the first report.
func (u *updater) setUpgradeStatusLocked(candidate proto.HubUpgradeCandidateID, checks []proto.HubUpgradeCheck, attempt *proto.HubUpgradeAttempt) {
	if u.upgradeStatus == nil && candidate == "" && attempt == nil {
		return
	}
	var epoch proto.HubUpgradeEpoch
	revision := 1
	if previous := u.upgradeStatus; previous != nil {
		epoch, revision = previous.Epoch, previous.Revision+1
	} else {
		epoch = proto.HubUpgradeEpoch(randomHex(16))
	}
	u.upgradeStatus = publicUpgradeStatus(&proto.HubUpgradeStatus{
		Epoch: epoch, Revision: revision, CandidateID: candidate, Checks: checks, Attempt: attempt,
		Risk: installupgrade.DecideHubUpgrade(checks, attempt),
	})
	if u.upgradeStatus.Risk != proto.HubUpgradeRiskClientCompatWarning {
		u.clientConfirmation = nil
	}
}

// publicUpgradeStatus copies only declared wire vocabulary. A producer may report recovery even if corruption
// makes the candidate and attempt IDs unavailable.
func publicUpgradeStatus(s *proto.HubUpgradeStatus) *proto.HubUpgradeStatus {
	if s == nil || s.Revision < 1 || int64(s.Revision) > 1<<53-1 || !upgradeOpaqueID.MatchString(s.Epoch.String()) {
		return nil
	}
	out := &proto.HubUpgradeStatus{Epoch: s.Epoch, Revision: s.Revision}
	if s.Risk.Valid() {
		out.Risk = s.Risk
	}
	if upgradeOpaqueID.MatchString(s.CandidateID.String()) {
		out.CandidateID = s.CandidateID
		out.NewlyIncompatibleCount = max(0, s.NewlyIncompatibleCount)
		out.PreviouslyIncompatibleCount = max(0, s.PreviouslyIncompatibleCount)
		for _, c := range s.Checks {
			if !c.Category.Valid() || !c.Severity.Valid() {
				continue
			}
			code, next := c.Code, c.NextStep
			if !code.Valid() {
				code = proto.HubUpgradeCodeCheckRequired
			}
			if !next.Valid() {
				next = proto.HubUpgradeNextStepReviewUpdate
			}
			check := proto.HubUpgradeCheck{Category: c.Category, Severity: c.Severity, Code: code, NextStep: next}
			if installupgrade.IsClientIncompatibility(check) {
				check.Severity = proto.HubUpgradeSeverityWarning
			}
			for _, affected := range c.Affected {
				if affected.Valid() {
					check.Affected = append(check.Affected, affected)
				}
			}
			out.Checks = append(out.Checks, check)
		}
	}
	if a := s.Attempt; a != nil && a.Phase.Valid() {
		attempt := &proto.HubUpgradeAttempt{Phase: a.Phase}
		if upgradeOpaqueID.MatchString(a.ID.String()) {
			attempt.ID = a.ID
		}
		if a.Percent != nil && *a.Percent >= 0 && *a.Percent <= 100 {
			attempt.Percent = new(*a.Percent)
		}
		if a.NextStep.Valid() {
			attempt.NextStep = a.NextStep
		}
		if a.Phase == proto.HubUpgradePhaseRecoveryBlocked {
			attempt.NextStep = proto.HubUpgradeNextStepInspectLocalRecovery
		}
		out.Attempt = attempt
	}
	return out
}

// controlledUpdateState projects a controlled phase into the states recognized by the shipped clients.
func controlledUpdateState(state string, status *proto.HubUpgradeStatus) string {
	if status == nil || status.Attempt == nil {
		return state
	}
	switch status.Attempt.Phase {
	case proto.HubUpgradePhaseBackingUp:
		return "downloading"
	case proto.HubUpgradePhaseSwitching:
		return "restarting"
	case proto.HubUpgradePhaseMayCommit, proto.HubUpgradePhaseConfirming:
		return "confirming"
	case proto.HubUpgradePhaseRecoveryBlocked:
		return "failed"
	}
	return state
}

var (
	upgradeOpaqueID     = lazyre.New(`^[a-f0-9]{32}$`)
	updatePublicVersion = lazyre.New(`^(v?[0-9]+(\.[0-9]+){0,2}([-+][0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?|web-dev-[a-f0-9]{12}-[0-9]{12}|(dev|[a-f0-9]{7,40})(-dirty)?(-[0-9]{12})?|latest)$`)
	updatePublicCommit  = lazyre.New(`^[a-f0-9]{40}(-dirty)?$`)
	updatePublicBackup  = lazyre.New(`^snapshot-[0-9]{20}-[a-f0-9]{12}$`)
	updateImageRegistry = lazyre.New(`^(?:[A-Za-z0-9][A-Za-z0-9.-]*|\[[a-fA-F0-9:]+\])(?::[0-9]+)?$`)
	updateImageRepo     = lazyre.New(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*$`)
	updateImageTag      = lazyre.New(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$`)
)

func publicUpdateVersion(version string) string {
	if len(version) <= 96 && updatePublicVersion.MatchString(version) {
		return version
	}
	return ""
}

func publicUpdateTimestamp(s string) string {
	if timestamp, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return timestamp.Format(time.RFC3339Nano)
	}
	return ""
}

// Pinned installations need the image reference to change the tag in compose. Admit only the canonical
// registry, repository and tag spelling that forms an image reference.
func publicUpdateImage(view *imageView) *imageView {
	if view == nil || !updateImageTag.MatchString(view.Tag) {
		return nil
	}
	im, err := update.ParseImage(view.Name + ":" + view.Tag)
	if err != nil || im.Name() != view.Name || im.Tag != view.Tag ||
		!updateImageRegistry.MatchString(im.Registry) || !updateImageRepo.MatchString(im.Repo) {
		return nil
	}
	return &imageView{Name: im.Name(), Tag: im.Tag, Pinned: im.Pinned()}
}

// publicUpdateView is the broadcast allowlist. Errors, descriptions, paths, URLs and arbitrary subprocess
// strings are useful to an authorized HTTP caller but are never copied into this event or its replay.
func publicUpdateView(v updateView, lang i18n.Lang) updateView {
	out := updateView{
		Version: publicUpdateVersion(v.Version), Build: v.Build, CanUpdate: v.CanUpdate,
		CanCancel: v.CanCancel, Cancelling: v.Cancelling, SupportsPreview: v.SupportsPreview,
		Auto: v.Auto, AutoUpdateNodes: v.AutoUpdateNodes, AutoNotice: v.AutoNotice, HideUpdateNotice: v.HideUpdateNotice, Confirmed: v.Confirmed,
		LastCheck: v.LastCheck, SourceBehind: v.SourceBehind, Process: v.Process,
		Busy: make([]busyItem, len(v.Busy)), Upgrade: publicUpgradeStatus(v.Upgrade),
	}
	switch v.Channel {
	case update.Release, update.Docker, update.Dev, update.ChannelBeta:
		out.Channel = v.Channel
	default:
		out.Channel = update.Dev
	}
	if out.Channel == update.Docker {
		out.Image = publicUpdateImage(v.Image)
	}
	switch v.Source {
	case "release", "beta", "web-dev":
		out.Source = v.Source
	default:
		out.Source = "release"
	}
	switch v.State {
	case "idle", "checking", "available", "downloading", "waiting_idle", "restarting", "confirming",
		"updated", "rolled_back", "failed", "resolving", "building", "backing_up", "applying_backup", "installing":
		out.State = v.State
	default:
		out.State = "idle"
	}
	out.State = controlledUpdateState(out.State, out.Upgrade)
	switch v.Progress {
	case "hub", "personad", "persona-hub", "persona-manager", "persona-node", "persona-link":
		out.Progress = v.Progress
	}
	if v.Why != "" {
		out.Why = su(lang, "broadcast_unavailable")
	}
	if v.Error != "" {
		out.Error = su(lang, "broadcast_error")
	}
	if out.Upgrade != nil {
		switch {
		case out.Upgrade.Attempt == nil && out.Upgrade.Risk == proto.HubUpgradeRiskHardBlock:
			out.Error = su(lang, "upgrade_checks_blocked")
			if v.BridgeVersion != nil {
				out.BridgeVersion = installupgrade.PublicBridgeVersion(*v.BridgeVersion)
				out.Error = i18n.Localize(installupgrade.BridgeMessage(*out.BridgeVersion), lang)
			}
			out.Why = out.Error
		case out.Upgrade.Attempt != nil && out.Upgrade.Attempt.Phase == proto.HubUpgradePhaseRecoveryBlocked:
			out.Error = su(lang, "broadcast_recovery")
			out.Why = out.Error
		}
	}
	for i := range out.Busy {
		// Only the count and a row identity are needed in the shared event. The authorized read can name the work.
		out.Busy[i] = busyItem{SessionID: strconv.Itoa(i + 1), Title: su(lang, "broadcast_busy")}
		switch code := v.Busy[i].Code; code {
		case busyConversationTurn, busyConversationNeedsYou, busyMachineRedeploying:
			out.Busy[i].Code = code
		}
	}
	if l := v.Latest; l != nil {
		out.Latest = &latestView{Version: publicUpdateVersion(l.Version), Build: l.Build, Released: l.Released,
			Newer: l.Newer, Bad: l.Bad, UpdatedAt: publicUpdateTimestamp(l.UpdatedAt)}
		if updatePublicCommit.MatchString(l.Commit) {
			out.Latest.Commit = l.Commit
		}
		if l.Branch == "main" {
			out.Latest.Branch = "main"
		}
		if updatePublicBackup.MatchString(l.BackupID) {
			out.Latest.BackupID = l.BackupID
		}
		if l.Held != "" {
			out.Latest.Held = su(lang, "broadcast_held")
		}
	}
	if d := v.Development; d != nil {
		out.Development = &developmentView{Configured: d.Configured, Branch: "main", BackupRetain: d.BackupRetain,
			BackupDirectoryIsDefault: d.BackupDirectoryIsDefault, BuiltinQuiesce: d.BuiltinQuiesce,
			CurrentUpdatedAt: publicUpdateTimestamp(d.CurrentUpdatedAt)}
		if updatePublicCommit.MatchString(d.CurrentCommit) {
			out.Development.CurrentCommit = d.CurrentCommit
		}
		if d.Why != "" {
			out.Development.Why = su(lang, "broadcast_unavailable")
		}
	}
	if b := v.Backup; b != nil && updatePublicBackup.MatchString(b.ID) {
		out.Backup = &update.DevelopmentBackup{ID: b.ID, Retained: b.Retained}
		for _, id := range b.Pruned {
			if updatePublicBackup.MatchString(id) {
				out.Backup.Pruned = append(out.Backup.Pruned, id)
			}
		}
	}
	out.DevelopmentProgress = publicDevelopmentProgress(v.DevelopmentProgress)
	// The layers are redacted by type (assistantwire.RedactedUpdateLayers has no title or ref field).
	out.Layers = v.Layers
	return out
}

func publicDevelopmentProgress(p *update.DevelopmentProgress) *update.DevelopmentProgress {
	if p == nil {
		return nil
	}
	for _, op := range []string{"build", "preflight", "backup", "prepare_backup"} {
		step := update.DevelopmentStep(op, p.Step)
		if step.Phase == "" || step.Phase != p.Phase || step.StepIndex != p.StepIndex || step.StepTotal != p.StepTotal {
			continue
		}
		step.ElapsedSeconds = p.ElapsedSeconds
		step.ItemDone, step.ItemTotal = p.ItemDone, p.ItemTotal
		step.BytesDone, step.BytesTotal, step.BytesPerSecond = p.BytesDone, p.BytesTotal, p.BytesPerSecond
		step.Percent = p.Percent
		return &step
	}
	return nil
}

type updateBroadcastEnvelope struct {
	Type   string          `json:"type"`
	Update json.RawMessage `json:"update"`
}

func (e updateBroadcastEnvelope) redacted(lang i18n.Lang) ([]byte, error) {
	var view updateView
	if err := json.Unmarshal(e.Update, &view); err != nil {
		return nil, err
	}
	projected := newHubUpdateEvent(publicUpdateView(view, lang))
	projected.Redacted = true
	return json.Marshal(projected)
}
