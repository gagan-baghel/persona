package extmgr

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/wireids"
)

func appointmentRevision(record extension.Record) db.AppointmentRevision {
	owner := assistantwire.AppointmentInstallation{
		Extension: wireids.ExtensionID(record.ID), StorageID: wireids.ExtensionID(record.StorageKey()),
		InstalledAt: record.InstalledAt.UTC().Truncate(time.Microsecond),
	}
	return db.AppointmentRevision{
		Owner: owner, Version: record.Version, Source: record.Source, BuiltinPredecessor: record.BuiltinPredecessor,
		UpdatedAt: record.UpdatedAt.UTC().Truncate(time.Microsecond), TrustedBuiltin: record.TrustedBuiltin(),
	}
}

func OwnerAppointmentRequest(req *http.Request) bool {
	roles := req.Header.Values(assistantwire.RoleHeader)
	if len(roles) != 1 || strings.TrimSpace(roles[0]) != roleFull || len(req.Header.Values(assistantwire.ExtensionHeader)) != 0 || req.Header.Get(extwire.HeaderPaired) == "1" {
		return false
	}
	caller := principalOf(req.Context())
	return caller.Role == roleFull && caller.Extension == "" && !caller.Paired
}

func (slot Installation) AppointmentRevision() db.AppointmentRevision {
	revision := appointmentRevision(slot.provider.Record)
	revision.FreshOfficial = slot.FreshOfficial()
	return revision
}

func (slot Installation) Appointment(ctx context.Context, ref wire.AppointmentRef) (db.TodoAppointment, error) {
	store, ok := slot.host.store.(interface {
		Appointment(context.Context, assistantwire.AppointmentInstallation, wire.AppointmentRef) (db.TodoAppointment, error)
	})
	record := slot.provider.Record
	if !ok || !record.Enabled || !slices.Contains(record.Granted.Hub, extension.ScopeAppointmentsRead) {
		return db.TodoAppointment{}, db.ErrAppointmentDenied
	}
	row, err := store.Appointment(ctx, slot.AppointmentRevision().Owner, ref)
	if slot.host.extensions.reg.SettingsMoved(record.ID, slot.epoch) {
		return db.TodoAppointment{}, db.ErrAppointmentDenied
	}
	return row, err
}

func (ps *extensions) appointmentCall(ctx context.Context, run *extension.Extension, method string, params json.RawMessage) (json.RawMessage, error) {
	var scope string
	switch method {
	case assistantwire.MethodAppointmentsAvailability:
		scope = extension.ScopeAppointmentsRead
	case assistantwire.MethodAppointmentsBook, assistantwire.MethodAppointmentsCancel, assistantwire.MethodAppointmentsFinish:
		scope = extension.ScopeAppointmentsManage
	case assistantwire.MethodAppointmentsRing, assistantwire.MethodAppointmentsStatus:
		scope = extension.ScopeAppointmentsCall
	default:
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: "unknown appointment operation"}
	}
	record := run.Record
	generation := host.InvocationRun(ctx)
	current := func() bool {
		if generation != "" && record.Granted.Storage == nil {
			runtime := ps.runtimeAt(record.ID)
			if runtime == nil || runtime.proc == nil || !runtime.proc.OwnsInvocation(ctx) {
				return false
			}
		}
		live := ps.reg.SnapshotExact(record.ID)
		return sameExtensionRevision(live, run) && live.Record.StorageKey() == record.StorageKey() &&
			live.Record.Enabled && live.Problem == "" && slices.Contains(live.Record.Granted.Hub, scope)
	}
	if !record.UsesPublicRuntime() || record.InstalledAt.IsZero() || !slices.Contains(record.Granted.Hub, scope) || !current() {
		data, _ := json.Marshal(struct {
			Scope string `json:"scope"`
		}{scope})
		return nil, &rpc.Error{Code: extension.CodePermissionDenied, Message: method + ": requires " + scope, Data: data}
	}
	if ps.h == nil {
		return nil, &rpc.Error{Code: assistantwire.CodeAssistantOffline, Message: errAssistantOffline.Error()}
	}
	revision := appointmentRevision(record)
	revision.FreshOfficial = !revision.TrustedBuiltin && ps.reg.ContributionProvider(ctx, run)
	ctx = db.WithAppointmentScope(ctx, revision, scope, generation, record.Granted.Storage != nil)
	var out json.RawMessage
	err := ps.h.kbAsk(assistantwire.WithAppointmentCaller(ctx, revision.Owner, current), method, params, &out)
	return out, err
}
