package extmgr

import (
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/extension"
	contract "github.com/nwverse/persona/server/internal/extension/hostmodule"
	"github.com/nwverse/persona/server/internal/extmgr/jobrunner"
	"github.com/nwverse/persona/server/internal/extmgr/storage"
)

// storageQueueDispatchMethod is a named constant so wire-type guards see no
// literal RPC method string at the host.Proc.Call site.
const storageQueueDispatchMethod = jobrunner.MethodDispatch

type storageQueueDispatchParams struct {
	Queue string          `json:"queue"`
	Job   storage.JobView `json:"job"`
}

type storageQueueDispatchResult struct {
	Action    string `json:"action,omitempty"`
	NotBefore int64  `json:"not_before,omitempty"`
}

type hubJobDispatchTarget struct {
	h *Manager
}

// IsHubOnCall reports whether ext currently resolves to an enabled, granted
// hub-hosted on_call process eligible for V1 storage queue auto-dispatch.
// Machine/node processes, attached remote processes, mesh members, disabled
// extensions and queues without storage.queues permission all return false.
func (t hubJobDispatchTarget) IsHubOnCall(ext contract.ModuleExtensionID, queue string) bool {
	return t.resolveHubOnCall(ext, queue) != nil
}

func (t hubJobDispatchTarget) resolveHubOnCall(ext contract.ModuleExtensionID, queue string) *hubExtension {
	h := t.h
	if h == nil || h.isMember() || h.extensions == nil || h.extensions.reg == nil {
		return nil
	}
	id := string(ext)
	p := h.extensions.reg.SnapshotExact(id)
	if p == nil || p.Manifest == nil || !p.Record.Enabled || p.Problem != "" || p.Record.Remote != nil {
		return nil
	}
	if !p.Manifest.Runtime.SpeaksRPC() || !slices.Contains(p.Manifest.Activation(), extension.OnCall) {
		return nil
	}
	grant := p.Record.Granted.Storage
	if grant == nil || !grant.Queues || !grant.Allows(queue) {
		return nil
	}
	hp := h.extensions.runtimeAt(id)
	if hp == nil || hp.proc == nil {
		return nil
	}
	spec := hp.proc.Spec()
	if !spec.RPC || !spec.OnCall || spec.Attached {
		return nil
	}
	return hp
}

// DispatchJob wakes an idle hub on_call process on demand through host.Proc.Call
// and delivers one claimed storage queue job. Any call error or malformed reply
// returns UnknownOutcome so the runner freezes the lease as unknown rather than
// blindly replaying an uncertain external effect.
func (t hubJobDispatchTarget) DispatchJob(ctx context.Context, claimed jobrunner.ClaimedJob) (jobrunner.Outcome, error) {
	hp := t.resolveHubOnCall(claimed.Extension(), claimed.Queue())
	if hp == nil {
		return jobrunner.UnknownOutcome(), jobrunner.ErrTargetUnavailable
	}
	params := storageQueueDispatchParams{
		Queue: claimed.Queue(),
		Job:   claimed.Job(),
	}
	var res storageQueueDispatchResult
	if err := hp.proc.Call(ctx, storageQueueDispatchMethod, params, &res); err != nil {
		return jobrunner.UnknownOutcome(), err
	}
	switch res.Action {
	case "", "ack":
		if res.NotBefore != 0 {
			return jobrunner.UnknownOutcome(), jobrunner.ErrInvalidOutcome
		}
		return jobrunner.AckOutcome(), nil
	case "retry":
		if res.NotBefore <= 0 {
			return jobrunner.UnknownOutcome(), jobrunner.ErrInvalidOutcome
		}
		return jobrunner.RetryOutcome(res.NotBefore), nil
	default:
		return jobrunner.UnknownOutcome(), jobrunner.ErrInvalidOutcome
	}
}

func (h *Manager) newJobRunner() *jobrunner.Runner {
	return h.newJobRunnerWith(jobrunner.NewStateStore())
}

func (h *Manager) newJobRunnerWith(store jobrunner.Store, opts ...jobrunner.Option) *jobrunner.Runner {
	return jobrunner.NewRunner(store, hubJobDispatchTarget{h: h}, opts...)
}

func (h *Manager) jobRunnerSetEnabled(enabled bool) {
	if h == nil || h.jobRunner == nil {
		return
	}
	h.jobRunner.SetEnabled(enabled)
}

func (h *Manager) jobRunnerDeclareQueue(decl jobrunner.QueueDeclaration) error {
	if h == nil || h.jobRunner == nil {
		return jobrunner.ErrRunnerDisabled
	}
	return h.jobRunner.DeclareQueue(decl)
}

func (h *Manager) jobRunnerEnableExtension(id string) (contract.Generation, error) {
	if h == nil || h.jobRunner == nil {
		return 0, jobrunner.ErrRunnerDisabled
	}
	return h.jobRunner.EnableExtension(contract.ModuleExtensionID(id))
}

func (h *Manager) jobRunnerDisableExtension(id string) {
	if h == nil || h.jobRunner == nil {
		return
	}
	h.jobRunner.DisableExtension(contract.ModuleExtensionID(id))
}

func (h *Manager) jobRunnerRemoveExtension(id string) {
	if h == nil || h.jobRunner == nil {
		return
	}
	h.jobRunner.RemoveExtension(contract.ModuleExtensionID(id))
}
