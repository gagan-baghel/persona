package assistant

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestManagerRestartSupervised(t *testing.T) {
	const id = "m-123abc"
	for _, tc := range []struct {
		name, deploy, override, invocation, label string
		pid                                       int
		supervised                                bool
	}{
		{name: "service flag alone", deploy: DeployService, pid: 42},
		{name: "systemd", deploy: DeployService, pid: 42, invocation: "service", supervised: true},
		{name: "installed launch agent", deploy: DeployService, pid: 42, label: managerconf.LaunchdLabel(id), supervised: true},
		{name: "terminal", deploy: DeployService, pid: 42, label: "0"},
		{name: "another launch agent", deploy: DeployService, pid: 42, label: managerconf.LaunchdLabel("other")},
		{name: "Docker main process", deploy: "docker", pid: 1, supervised: true},
		{name: "manual shell in Docker", deploy: "docker", pid: 42},
		{name: "explicit supervisor", deploy: "external", pid: 42, override: "1", supervised: true},
		{name: "child of a supervised hub", deploy: "child", pid: 42, override: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PERSONA_SUPERVISED", tc.override)
			t.Setenv("INVOCATION_ID", tc.invocation)
			t.Setenv("XPC_SERVICE_NAME", tc.label)
			if got := managerRestartSupervised(id, tc.deploy, tc.pid); got != tc.supervised {
				t.Errorf("supervised = %v, want %v", got, tc.supervised)
			}
		})
	}
}

func TestManagerRestartIsOnlyOnTheHubBus(t *testing.T) {
	b := NewBusHub(BusOptions{StopForRestart: func() {}})
	b.svc = New(Options{Hub: b})
	close(b.helloed)
	_, err := b.Answer(t.Context(), assistantwire.MethodManagerRestart, []byte(`{}`))
	var refused *rpc.Error
	if !errors.As(err, &refused) || refused.Code != bus.CodeUnknownMethod {
		t.Fatalf("local manager.restart returned %v, want unknown method", err)
	}
}
