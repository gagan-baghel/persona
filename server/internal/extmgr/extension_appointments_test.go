package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAppointmentsRequireLiveNamedGrant(t *testing.T) {
	manager := newTestManager(t)
	installed := time.Now().UTC().Truncate(time.Microsecond)
	spec := func(id string, grants extension.Permissions) host.Spec {
		t.Helper()
		kbExtensionSpec(t, manager, id, grants)
		entry := manager.extensions.reg.GetExact(id)
		entry.Record.InstalledAt, entry.Record.Source = installed, extension.SourceInstalled
		runtime, err := manager.extensions.specOf(t.Context(), entry, &hubExtension{id: id})
		if err != nil {
			t.Fatal(err)
		}
		return runtime
	}
	full := spec("sample-full", extension.Permissions{HubAPI: true})
	todos := spec("sample-todos", extension.Permissions{Hub: []string{extension.ScopeTodosWrite, extension.ScopeTodosRead}})
	reader := spec("sample-reader", extension.Permissions{Hub: []string{extension.ScopeAppointmentsRead}})
	writer := spec("sample-writer", extension.Permissions{Hub: []string{extension.ScopeAppointmentsManage}})
	caller := spec("sample-caller", extension.Permissions{Hub: []string{extension.ScopeAppointmentsCall}})
	var callers []assistantwire.AppointmentInstallation
	var forwarded context.Context
	manager.opts.Assistant = func(ctx context.Context, method string, raw json.RawMessage) (json.RawMessage, error) {
		caller, ok := assistantwire.AppointmentCaller(ctx)
		if !ok || caller.StorageID != caller.Extension || !caller.InstalledAt.Equal(installed) {
			t.Errorf("missing or untrusted caller: %+v", caller)
		}
		forwarded = ctx
		callers = append(callers, caller)
		return json.RawMessage(`{"state":"absent"}`), nil
	}
	check := func(handle rpc.Handler, method, want string) {
		t.Helper()
		before := len(callers)
		_, err := handle(t.Context(), method, json.RawMessage(`{"external_ref":"visit"}`))
		if want == "" {
			var refusal *rpc.Error
			if !errors.As(err, &refusal) || refusal.Code != extension.CodePermissionDenied || len(callers) != before {
				t.Fatalf("%s reached Assistant or returned wrong error: %v", method, err)
			}
		} else if err != nil || len(callers) != before+1 || string(callers[before].Extension) != want {
			t.Fatalf("%s: %+v %v, want %s", method, callers, err, want)
		}
	}
	for _, method := range []string{"appointments.availability", "appointments.book", "appointments.finish", "appointments.cancel"} {
		check(full.Handle, method, "")
		check(todos.Handle, method, "")
		if method == "appointments.availability" {
			check(reader.Handle, method, "sample-reader")
			check(writer.Handle, method, "")
		} else {
			check(reader.Handle, method, "")
			check(writer.Handle, method, "sample-writer")
		}
	}
	run := manager.extensions.reg.GetExact("sample-writer")
	run.Record.UpdatedAt = time.Now()
	if _, ok := assistantwire.AppointmentCaller(forwarded); ok {
		t.Fatal("an in-flight request kept its retired grant")
	}
	check(writer.Handle, "appointments.book", "")
	manager.extensions.reg.GetExact("sample-reader").Record.Granted.Hub = nil
	check(reader.Handle, "appointments.availability", "")
	for _, method := range []string{"appointments.ring", "appointments.status"} {
		for _, other := range []host.Spec{full, todos, writer, reader} {
			check(other.Handle, method, "")
		}
		check(caller.Handle, method, "sample-caller")
	}
	entry := manager.extensions.reg.GetExact("sample-caller")
	entry.Record.Enabled = false
	if _, ok := assistantwire.AppointmentCaller(forwarded); ok {
		t.Fatal("in-flight call retained a disabled runtime")
	}
	check(caller.Handle, "appointments.ring", "")
	check(caller.Handle, "appointments.status", "")
	entry.Record.Enabled, entry.Record.UpdatedAt = true, time.Now()
	check(caller.Handle, "appointments.ring", "")
	check(caller.Handle, "appointments.status", "")
}

func TestNotifyInstallationFollowsGrantNotBearer(t *testing.T) {
	manager := newTestManager(t)
	kbExtensionSpec(t, manager, "reminders", extension.Permissions{Hub: []string{extension.ScopeNotify}})
	run := manager.extensions.reg.GetExact("reminders")
	run.Record.Source, run.Record.InstalledAt = extension.SourceInstalled, time.Now()
	var token startToken
	issue := func(all bool) extwire.Authorized {
		raw := token.renew(manager.extensions, run, all)
		return manager.authorize(extwire.Authorize{Hash: hashToken(raw), Pattern: "POST /api/v1/notify", Path: "/api/v1/notify", Method: "POST"})
	}
	first := issue(false)
	if !first.OK || first.NotifyInstallation == "" || issue(false).NotifyInstallation != first.NotifyInstallation {
		t.Fatal("explicit notify grant lost its installation on token rotation")
	}
	run.Record.InstalledAt = run.Record.InstalledAt.Add(time.Hour)
	if next := issue(false); !next.OK || next.NotifyInstallation == "" || next.NotifyInstallation == first.NotifyInstallation {
		t.Fatal("reinstallation reused an old notification namespace")
	}
	if legacy := issue(true); !legacy.OK || legacy.NotifyInstallation != "" {
		t.Fatal("a legacy blanket token gained occurrence or destination authority")
	}
}
