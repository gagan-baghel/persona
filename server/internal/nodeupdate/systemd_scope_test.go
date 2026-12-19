package nodeupdate

import "testing"

func TestClassifySystemdScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cgroup string
		want   string
	}{
		{
			name:   "cgroup v2 user service",
			cgroup: "0::/user.slice/user-1001.slice/user@1001.service/app.slice/persona-node.scope\n",
			want:   systemdScopeUser,
		},
		{
			name:   "cgroup v2 user app slice",
			cgroup: "0::/user.slice/user-1001.slice/app-org.slice/persona.scope",
			want:   systemdScopeUser,
		},
		{
			name:   "cgroup v1 system service on systemd controller",
			cgroup: "12:name=systemd:/system.slice/personad.service\n",
			want:   systemdScopeSystem,
		},
		{
			name: "cgroup v1 custom resource slice (the reported production layout)",
			cgroup: "12:memory:/asuna-worker.slice/asuna-worker.service\n" +
				"11:name=systemd:/asuna-worker.slice/asuna-worker.service\n",
			want: systemdScopeSystem,
		},
		{
			name:   "cgroup v2 custom system slice",
			cgroup: "0::/asuna-worker.slice/asuna-worker.service",
			want:   systemdScopeSystem,
		},
		{
			name:   "cgroup v2 system slice service",
			cgroup: "0::/system.slice/personad.service",
			want:   systemdScopeSystem,
		},
		{
			name:   "root init scope is a system scope",
			cgroup: "0::/init.scope",
			want:   systemdScopeSystem,
		},
		{
			name:   "container root cgroup with no unit is unknown",
			cgroup: "0::/",
			want:   systemdScopeUnknown,
		},
		{
			name:   "empty cgroup is unknown",
			cgroup: "",
			want:   systemdScopeUnknown,
		},
		{
			name: "other v1 controllers do not name the unit",
			cgroup: "10:devices:/system.slice/personad.service\n" +
				"9:memory:/system.slice/personad.service\n",
			want: systemdScopeUnknown,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := classifySystemdScope(tc.cgroup); got != tc.want {
				t.Fatalf("classifySystemdScope() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestResolveSystemdWatchdog(t *testing.T) {
	for _, tc := range []struct {
		name       string
		scope      string
		euid       int
		supervised bool
		wantKind   string
		wantReason bool
	}{
		{name: "user unit always uses the user transient unit", scope: systemdScopeUser, euid: 1001, wantKind: watchdogSystemdUser},
		{name: "root system unit uses the system transient unit", scope: systemdScopeSystem, euid: 0, wantKind: watchdogSystemdSystem},
		{name: "unknown scope as root uses the system unit", scope: systemdScopeUnknown, euid: 0, wantKind: watchdogSystemdSystem},
		{name: "unprivileged system unit without supervisor fails closed", scope: systemdScopeSystem, euid: 1001, wantReason: true},
		{name: "unprivileged unknown scope without supervisor fails closed", scope: systemdScopeUnknown, euid: 1001, wantReason: true},
		{name: "unprivileged system unit with explicit supervisor detaches", scope: systemdScopeSystem, euid: 1001, supervised: true, wantKind: watchdogDetached},
		{name: "unprivileged unknown scope with explicit supervisor detaches", scope: systemdScopeUnknown, euid: 1001, supervised: true, wantKind: watchdogDetached},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kind, reason := resolveSystemdWatchdog(tc.scope, tc.euid, tc.supervised)
			if tc.wantReason {
				if reason == "" {
					t.Fatal("expected an actionable refusal reason, got none")
				}
				if reason != systemdSystemUnsupervised {
					t.Fatalf("reason = %q, want %q", reason, systemdSystemUnsupervised)
				}
				return
			}
			if reason != "" {
				t.Fatalf("unexpected refusal reason %q", reason)
			}
			if kind != tc.wantKind {
				t.Fatalf("kind = %v, want %v", kind, tc.wantKind)
			}
		})
	}
}
