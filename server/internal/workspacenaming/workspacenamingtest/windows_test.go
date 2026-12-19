package workspacenamingtest

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/workspacenaming"
)

// The plan a Windows node would make, on any host: complete, spelled with the Windows home and backslashes, and a
// frozen plan the manager accepts as it is (workspacenaming.CheckPlan).
func TestWindowsPreview(t *testing.T) {
	id, _ := repository.Parse("https://github.com/example/web", "")
	src := workspacenaming.Source{Manager: "example", TodoID: "todo_123", Title: "Fix login", MachineID: "box",
		PlannedAt: time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC), Timezone: "UTC", Rules: workspacenaming.Defaults(),
		Layout: repository.LayoutContainer,
		Repositories: repository.PreparationSnapshot{SchemaVersion: 1, Manager: "example", TodoID: "todo_123",
			Repositories: []repository.PreparationRepository{{RepoID: "web", RequestedRef: repository.RequestedRef{Kind: "default"},
				SourceSnapshot: repository.SourceSnapshot{Identity: id}}}}}
	const home = `C:\Users\example`
	p := WindowsPreview(src, home)
	if p.Status != "complete" || p.Plan == nil {
		t.Fatalf("preview = %+v", p)
	}
	plan := *p.Plan
	if plan.Node != (workspacenaming.NodeContext{Home: home, PathFlavor: "windows"}) {
		t.Fatalf("node = %+v", plan.Node)
	}
	paths := []string{plan.BasePath, plan.RootPath}
	for _, r := range plan.Repositories {
		paths = append(paths, r.AbsolutePath)
	}
	for _, path := range paths {
		if !strings.HasPrefix(path, home+`\`) || strings.Contains(path, "/") {
			t.Fatalf("not a Windows node's path: %q", path)
		}
	}
	if err := workspacenaming.CheckPlan(plan); err != nil {
		t.Fatalf("the manager refuses the plan: %v", err)
	}
}
