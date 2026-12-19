package extmgr

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

type scopedReviewer interface {
	RunScopedReview(context.Context, wireids.MachineID, wireids.SessionID, bool, wire.ReviewSource, wire.ReviewRunParams, func() bool) (wire.ReviewRunResult, error)
}

func (slot Installation) SamePackage(other Installation) bool {
	if slot.host != other.host || slot.provider == nil || other.provider == nil {
		return false
	}
	previous, next := slot.provider.Record, other.provider.Record
	return previous.ID == next.ID && previous.InstalledAt.Equal(next.InstalledAt) && previous.Source == next.Source &&
		previous.Version == next.Version && previous.PackageDigest == next.PackageDigest && previous.MarketKey == next.MarketKey
}

// ReviewSettingKey keeps the original keys through a verified handoff. An
// independent install must never reuse another installation's file grants.
func (slot Installation) ReviewSettingKey(key string) string {
	if slot.FreshOfficial() {
		return key + ".installed." + strconv.FormatInt(slot.provider.Record.InstalledAt.UnixMicro(), 10)
	}
	return key
}

func (slot Installation) ReviewTool(ctx context.Context, name string) (proto.Tool, bool) {
	if !reviewGranted(slot.provider) {
		return proto.Tool{}, false
	}
	return slot.ReadTool(ctx, name)
}

func (slot Installation) CallReviewTool(ctx context.Context, machine, session, name string, args json.RawMessage, assistant bool) proto.ToolResult {
	if !reviewGranted(slot.provider) {
		return proto.TextResult("review unavailable", true)
	}
	return slot.CallReadTool(ctx, machine, session, name, args, assistant)
}

type reviewInvocation struct {
	ctx        context.Context
	by         asker
	owner      bool
	source     wire.ReviewSource
	generation uint64
	install    *extension.Extension
}

func reviewGranted(program *extension.Extension) bool {
	return program != nil && program.Manifest != nil && program.Record.UsesPublicRuntime() && program.Record.Remote == nil &&
		!program.Record.InstalledAt.IsZero() && program.Record.Enabled && program.Problem == "" &&
		slices.Contains(program.Record.Granted.Hub, extension.ScopeReviewRun) &&
		slices.Contains(program.Manifest.Permissions.Hub, extension.ScopeReviewRun)
}

func (runtime *hubExtension) issueReviewTicket(ctx context.Context, program *extension.Extension, by asker, assistant bool, params wire.MCPToolCallParams) wire.ReviewTicket {
	main, guest, marked := connector.ToolCallScopeOf(ctx)
	if !reviewGranted(program) || !marked || guest || !main || by.machine == "" || by.session == "" || len(params.Args) > 64<<10 ||
		assistant && (!connector.OwnerCallerOf(ctx) || string(params.ConversationID) != by.session) {
		return ""
	}
	var args map[string]json.RawMessage
	if json.Unmarshal(params.Args, &args) != nil {
		return ""
	}
	for key := range args {
		if key != "plan_id" && key != "todo_id" && key != "context_files" {
			delete(args, key)
		}
	}
	var source wire.ReviewSource
	raw, err := json.Marshal(args)
	generation := runtime.proc.Generation()
	if err != nil || generation == 0 || wire.ValidateJSON("ReviewSource", raw) != nil || json.Unmarshal(raw, &source) != nil || !assistant && source.PlanID != "" {
		return ""
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	ticket := wire.ReviewTicket(hex.EncodeToString(nonce[:]))
	runtime.reviewTickets.Store(ticket, reviewInvocation{ctx, by, assistant, source, generation, program})
	return ticket
}

func (ps *extensions) runReview(ctx context.Context, run *extension.Extension, runtime *hubExtension, epoch *uint64, params json.RawMessage) (any, error) {
	var request wire.ReviewRunParams
	if len(params) > 64<<10 || wire.ValidateParams("review.run", params) != nil || json.Unmarshal(params, &request) != nil ||
		len(request.Instructions) > 8192 || strings.TrimSpace(request.Instructions) == "" {
		return nil, &rpc.Error{Code: bus.CodeInvalidParams, Message: "invalid review request"}
	}
	denied := &rpc.Error{Code: extension.CodePermissionDenied, Message: "review requires a live tool call and explicit access"}
	if ps.reg == nil || ps.h == nil || runtime == nil || runtime.proc == nil || epoch == nil || !reviewGranted(run) || !runtime.proc.OwnsInvocation(ctx) {
		return nil, denied
	}
	value, ok := runtime.reviewTickets.LoadAndDelete(request.Ticket)
	if !ok {
		return nil, denied
	}
	invocation := value.(reviewInvocation)
	current := func() bool {
		live, revision := ps.reg.SnapshotExactWithSettingsEpoch(run.Record.ID)
		return invocation.ctx.Err() == nil && revision == *epoch && revision%2 == 0 &&
			sameExtensionRevision(live, run) && sameExtensionRevision(live, invocation.install) && reviewGranted(live) &&
			live.Record.StorageKey() == run.Record.StorageKey() && live.Record.StorageKey() == invocation.install.Record.StorageKey() &&
			ps.runtimeAt(run.Record.ID) == runtime &&
			runtime.proc.Generation() == invocation.generation && runtime.proc.OwnsInvocation(ctx)
	}
	if !current() || ps.h.opts.ScopedReview == nil {
		return nil, denied
	}
	call, cancel := context.WithCancel(invocation.ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	result, err := ps.h.opts.ScopedReview.RunScopedReview(call, wireids.MachineID(invocation.by.machine), wireids.SessionID(invocation.by.session), invocation.owner, invocation.source, request, current)
	if !current() {
		return nil, denied
	}
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(result)
	if err != nil || wire.ValidateResult("review.run", raw) != nil {
		return nil, &rpc.Error{Code: "review_unavailable", Message: "invalid review result"}
	}
	return json.RawMessage(raw), nil
}
