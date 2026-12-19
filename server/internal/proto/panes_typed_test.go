package proto

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/wireids"
)

func TestPaneWireFieldTypes(t *testing.T) {
	stringType := reflect.TypeFor[string]()
	idTypes := []reflect.Type{
		reflect.TypeFor[PaneTabID](),
		reflect.TypeFor[PaneWorkspaceID](),
		reflect.TypeFor[WorktreePresetID](),
		reflect.TypeFor[PaneHostID](),
		reflect.TypeFor[WorktreeInstanceID](),
		reflect.TypeFor[wireids.SessionID](),
	}
	seen := map[reflect.Type]string{}
	for _, idType := range idTypes {
		if idType == stringType || idType.Kind() != reflect.String {
			t.Fatalf("%v must be a named string type, got kind %v", idType, idType.Kind())
		}
		if previous, ok := seen[idType]; ok {
			t.Fatalf("ID types %s and %s must be distinct", previous, idType)
		}
		seen[idType] = idType.String()
	}

	tests := []struct {
		container any
		field     string
		want      reflect.Type
	}{
		{PaneHost{}, "Kind", reflect.TypeFor[PaneHostKind]()},
		{PaneSpace{}, "ID", reflect.TypeFor[PaneWorkspaceID]()},
		{PaneSpace{}, "Role", reflect.TypeFor[PaneSpaceRole]()},
		{PaneTab{}, "ID", reflect.TypeFor[PaneTabID]()},
		{PaneTab{}, "WorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{PaneItem{}, "TabID", reflect.TypeFor[PaneTabID]()},
		{PaneItem{}, "WorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{PaneItem{}, "Status", reflect.TypeFor[PaneItemStatus]()},
		{PaneItem{}, "SessionID", reflect.TypeFor[wireids.SessionID]()},
		{NewShellResult{}, "TabID", reflect.TypeFor[PaneTabID]()},
		{WorktreePreset{}, "ID", reflect.TypeFor[WorktreePresetID]()},
		{WorktreeAdded{}, "WorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{WorktreeCreateResult{}, "WorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{WorktreeCreateResult{}, "ParentWorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{WorktreeCreateResult{}, "TabID", reflect.TypeFor[PaneTabID]()},
		{WorktreeDeletePreview{}, "WorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{WorktreeDeletePreview{}, "Kind", reflect.TypeFor[WorktreeDeletePreviewKind]()},
		{WorktreeDeletePreview{}, "HostID", reflect.TypeFor[PaneHostID]()},
		{WorktreeDeletePreview{}, "InstanceID", reflect.TypeFor[WorktreeInstanceID]()},
		{WorktreeDeleteResult{}, "WorkspaceID", reflect.TypeFor[PaneWorkspaceID]()},
		{WorktreeDeleteResult{}, "State", reflect.TypeFor[WorktreeDeleteResultState]()},
	}
	for _, tc := range tests {
		structType := reflect.TypeOf(tc.container)
		structField, found := structType.FieldByName(tc.field)
		if !found {
			t.Fatalf("%s has no field %s", structType, tc.field)
		}
		if structField.Type != tc.want {
			t.Fatalf("%s.%s = %v, want %v", structType, tc.field, structField.Type, tc.want)
		}
	}
}

func TestPaneWireIDStrings(t *testing.T) {
	tests := []struct {
		name string
		id   interface{ String() string }
		want string
	}{
		{"tab", PaneTabID("tab-1"), "tab-1"},
		{"workspace", PaneWorkspaceID("workspace-1"), "workspace-1"},
		{"preset", WorktreePresetID("preset-1"), "preset-1"},
		{"host", PaneHostID("host-1"), "host-1"},
		{"instance", WorktreeInstanceID("instance-1"), "instance-1"},
		{"session", wireids.SessionID("session-1"), "session-1"},
	}
	for _, tc := range tests {
		if got := tc.id.String(); got != tc.want {
			t.Fatalf("%s String() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestPaneHostKindValid(t *testing.T) {
	want := []PaneHostKind{
		PaneHostKindHerdr,
		PaneHostKindOrca,
		PaneHostKindHerdrCore,
		PaneHostKindBotmux,
		PaneHostKindTern,
		PaneHostKindRex,
		PaneHostKindTmux,
	}
	assertPaneEnum(t, "PaneHostKind", PaneHostKinds, want,
		[]string{"herdr", "orca", "herdr-core", "botmux", "tern", "rex", "tmux"},
		[]PaneHostKind{"", "HERDR", "future-host"})
}

func TestPaneItemStatusValid(t *testing.T) {
	want := []PaneItemStatus{
		PaneItemStatusIdle,
		PaneItemStatusWorking,
		PaneItemStatusBlocked,
		PaneItemStatusDone,
		PaneItemStatusUnknown,
		PaneItemStatusOffline,
		PaneItemStatusInterrupted,
	}
	assertPaneEnum(t, "PaneItemStatus", PaneItemStatuses, want,
		[]string{"idle", "working", "blocked", "done", "unknown", "offline", "interrupted"},
		[]PaneItemStatus{"", "IDLE", "future-status"})
}

func TestPaneSpaceRoleValid(t *testing.T) {
	assertPaneEnum(t, "PaneSpaceRole", PaneSpaceRoles, []PaneSpaceRole{PaneSpaceRoleHome}, []string{"home"},
		[]PaneSpaceRole{"", "HOME", "future-role"})
}

func TestWorktreeDeletePreviewKindValid(t *testing.T) {
	want := []WorktreeDeletePreviewKind{
		WorktreeDeletePreviewKindHerdr,
		WorktreeDeletePreviewKindOrca,
		WorktreeDeletePreviewKindPaseo,
		WorktreeDeletePreviewKindCindy,
		WorktreeDeletePreviewKindT3Code,
	}
	assertPaneEnum(t, "WorktreeDeletePreviewKind", WorktreeDeletePreviewKinds, want,
		[]string{"herdr", "orca", "paseo", "cindy", "t3code"},
		[]WorktreeDeletePreviewKind{"", "ORCA", "future-engine"})
}

func TestWorktreeDeleteResultStateValid(t *testing.T) {
	want := []WorktreeDeleteResultState{
		WorktreeDeleteResultStateUnknown,
		WorktreeDeleteResultStatePresent,
		WorktreeDeleteResultStateRemoving,
		WorktreeDeleteResultStateRemoved,
		WorktreeDeleteResultStatePreviewRevoked,
	}
	assertPaneEnum(t, "WorktreeDeleteResultState", WorktreeDeleteResultStates, want,
		[]string{"unknown", "present", "removing", "removed", "preview_revoked"},
		[]WorktreeDeleteResultState{"", "REMOVED", "future-state"})
}

type paneEnum interface {
	~string
	Valid() bool
}

func assertPaneEnum[T paneEnum](t *testing.T, name string, got []T, want []T, wantStrings []string, invalid []T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s values = %v, want %v", name, got, want)
	}
	for i, value := range got {
		if string(value) != wantStrings[i] {
			t.Fatalf("%s[%d] = %q, want %q", name, i, value, wantStrings[i])
		}
		if !value.Valid() {
			t.Fatalf("known %s value %q reported invalid", name, value)
		}
	}
	for _, value := range invalid {
		if value.Valid() {
			t.Fatalf("unknown %s value %q reported valid", name, value)
		}
	}
}

func TestPaneWireJSONRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want any
	}{
		{
			name: "panes response",
			raw:  `{"hosts":[{"kind":"herdr","stream":true,"control":true,"new_tab":true,"worktree":true,"abilities":{"rename":true,"close_pane":true,"split":true,"close_tab":true,"git":true,"run_here":true,"home_space":true},"workspaces":[{"id":"workspace-1","label":"Workspace","number":1,"cwd":"/workspace","branch":"main"},{"id":"workspace-2","label":"Persona ~/","number":2,"role":"home"}],"tabs":[{"id":"tab-1","workspace_id":"workspace-1","label":"Tab","number":1}],"panes":[{"pane":"pane-1","terminal":"pane:pane-1","tab_id":"tab-1","workspace_id":"workspace-1","agent":"claude","status":"working","title":"Title","cwd":"/workspace","session_id":"session-1","foreground":"zsh","agent_session":"old-session"}]}]}`,
			want: PanesResponse{Hosts: []PaneHost{{
				Kind:     PaneHostKindHerdr,
				Stream:   true,
				Control:  true,
				NewTab:   true,
				Worktree: true,
				Abilities: &PaneAbilities{
					Rename: true, ClosePane: true, Split: true, CloseTab: true, Git: true, RunHere: true, HomeSpace: true,
				},
				Workspaces: []PaneSpace{{
					ID: PaneWorkspaceID("workspace-1"), Label: "Workspace", Number: 1, Cwd: "/workspace", Branch: "main",
				}, {
					ID: PaneWorkspaceID("workspace-2"), Label: "Persona ~/", Number: 2, Role: PaneSpaceRoleHome,
				}},
				Tabs: []PaneTab{{
					ID: PaneTabID("tab-1"), WorkspaceID: PaneWorkspaceID("workspace-1"), Label: "Tab", Number: 1,
				}},
				Panes: []PaneItem{{
					Pane: "pane-1", Terminal: "pane:pane-1", TabID: PaneTabID("tab-1"),
					WorkspaceID: PaneWorkspaceID("workspace-1"), Agent: "claude", Status: PaneItemStatusWorking,
					Title: "Title", Cwd: "/workspace", SessionID: wireids.SessionID("session-1"),
					Foreground: "zsh", AgentSession: "old-session",
				}},
			}}},
		},
		{
			name: "new shell",
			raw:  `{"pane":"pane-1","terminal":"pane:pane-1","tab_id":"tab-1"}`,
			want: NewShellResult{Pane: "pane-1", Terminal: "pane:pane-1", TabID: PaneTabID("tab-1")},
		},
		{
			name: "worktree preset",
			raw:  `{"id":"preset-1","name":"Sparse","directories":["api","web"]}`,
			want: WorktreePreset{
				ID: WorktreePresetID("preset-1"), Name: "Sparse", Directories: []string{"api", "web"},
			},
		},
		{
			name: "worktree added",
			raw:  `{"path":"/workspace/wt","branch":"feature/x","root":"/workspace","workspace_id":"workspace-1"}`,
			want: WorktreeAdded{
				Path: "/workspace/wt", Branch: "feature/x", Root: "/workspace",
				WorkspaceID: PaneWorkspaceID("workspace-1"),
			},
		},
		{
			name: "worktree create result",
			raw:  `{"workspace_id":"workspace-1","parent_workspace_id":"workspace-root","tab_id":"tab-1","pane":"pane-1","terminal":"pane:pane-1","path":"/workspace/wt","branch":"feature/x"}`,
			want: WorktreeCreateResult{
				WorkspaceID:       PaneWorkspaceID("workspace-1"),
				ParentWorkspaceID: PaneWorkspaceID("workspace-root"),
				TabID:             PaneTabID("tab-1"), Pane: "pane-1", Terminal: "pane:pane-1",
				Path: "/workspace/wt", Branch: "feature/x",
			},
		},
		{
			name: "worktree delete preview",
			raw:  `{"workspace_id":"workspace-1","kind":"orca","host_id":"host-1","instance_id":"instance-1","path":"/workspace/wt","branch":"feature/x","dirty":2,"folder":true,"preview_token":"token-1"}`,
			want: WorktreeDeletePreview{
				WorkspaceID: PaneWorkspaceID("workspace-1"), Kind: WorktreeDeletePreviewKindOrca,
				HostID: PaneHostID("host-1"), InstanceID: WorktreeInstanceID("instance-1"),
				Path: "/workspace/wt", Branch: "feature/x", Dirty: 2, Folder: true, PreviewToken: "token-1",
			},
		},
		{
			name: "worktree delete result",
			raw:  `{"workspace_id":"workspace-1","removed":true,"state":"removed","branch_deleted":true,"can_revoke_preview":true,"revoked_preview_token":"token-1"}`,
			want: WorktreeDeleteResult{
				WorkspaceID: PaneWorkspaceID("workspace-1"), Removed: true, State: WorktreeDeleteResultStateRemoved,
				BranchDeleted: true, CanRevokePreview: true, RevokedPreviewToken: "token-1",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			decoded := reflect.New(reflect.TypeOf(tc.want))
			if err := json.Unmarshal([]byte(tc.raw), decoded.Interface()); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if !reflect.DeepEqual(decoded.Elem().Interface(), tc.want) {
				t.Fatalf("decoded mismatch:\n got %#v\nwant %#v", decoded.Elem().Interface(), tc.want)
			}
			encoded, err := json.Marshal(decoded.Interface())
			if err != nil {
				t.Fatalf("marshal decoded value: %v", err)
			}
			if string(encoded) != tc.raw {
				t.Fatalf("JSON round-trip changed bytes:\n got %s\nwant %s", encoded, tc.raw)
			}
		})
	}
}

func TestPaneUnknownEnumValuesPassThrough(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		sink any
		want func() any
	}{
		{
			name: "host kind",
			raw:  `"future-host"`,
			sink: new(PaneHostKind),
			want: func() any { value := PaneHostKind("future-host"); return &value },
		},
		{
			name: "pane status",
			raw:  `"future-status"`,
			sink: new(PaneItemStatus),
			want: func() any { value := PaneItemStatus("future-status"); return &value },
		},
		{
			name: "space role",
			raw:  `"future-role"`,
			sink: new(PaneSpaceRole),
			want: func() any { value := PaneSpaceRole("future-role"); return &value },
		},
		{
			name: "delete preview kind",
			raw:  `"future-engine"`,
			sink: new(WorktreeDeletePreviewKind),
			want: func() any { value := WorktreeDeletePreviewKind("future-engine"); return &value },
		},
		{
			name: "delete result state",
			raw:  `"future-state"`,
			sink: new(WorktreeDeleteResultState),
			want: func() any { value := WorktreeDeleteResultState("future-state"); return &value },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(tc.raw), tc.sink); err != nil {
				t.Fatalf("unknown enum unmarshal failed: %v", err)
			}
			if !reflect.DeepEqual(tc.sink, tc.want()) {
				t.Fatalf("decoded unknown enum = %#v, want %#v", tc.sink, tc.want())
			}
			validator := tc.sink.(interface{ Valid() bool })
			if validator.Valid() {
				t.Fatalf("unknown enum reported valid: %#v", tc.sink)
			}
			encoded, err := json.Marshal(tc.sink)
			if err != nil {
				t.Fatalf("marshal unknown enum: %v", err)
			}
			if string(encoded) != tc.raw {
				t.Fatalf("unknown enum changed wire bytes:\n got %s\nwant %s", encoded, tc.raw)
			}
		})
	}
}
