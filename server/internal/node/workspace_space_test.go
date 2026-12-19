package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	localws "github.com/nwverse/persona/server/internal/taskworkspace/local"
)

func TestSpaceWorkspaceSiblingIsolationReuseAndClaudeAccess(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".persona")
	space := filepath.Join(state, "tracks", "example-space")
	if err := os.MkdirAll(space, 0o700); err != nil {
		t.Fatal(err)
	}
	n := &Node{home: home, dir: state}
	req := nodeproto.SpaceWorkspaceRequest{
		TodoID: "todo_space123", Slug: "example-space", SpaceDir: space, TargetSubpath: "trips",
		Categories: []string{"health"}, CategoriesKnown: true,
	}
	created, err := n.prepareSpaceWorkspace(context.Background(), req)
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	want := filepath.Join(state, "space-work", "example-space", "todo_space123")
	if created.Path != want {
		t.Fatalf("path = %q, want %q", created.Path, want)
	}
	if strings.HasPrefix(created.Path, space+string(filepath.Separator)) {
		t.Fatalf("managed cwd %q is a descendant of the Space %q", created.Path, space)
	}
	if st, err := os.Stat(created.Path); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("managed dir stat=%v err=%v", st, err)
	}
	if st, err := os.Stat(filepath.Join(space, "trips")); err != nil || !st.IsDir() {
		t.Fatalf("target subdirectory was not created: %v", err)
	}
	if err := n.guardAgentDirectory(context.Background(), created.Path); err != nil {
		t.Fatalf("guard rejected managed space-work dir: %v", err)
	}
	note := filepath.Join(created.Path, "notes.md")
	if err := os.WriteFile(note, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	reused, err := n.prepareSpaceWorkspace(context.Background(), req)
	if err != nil || !reused.Reused || reused.Created {
		t.Fatalf("reuse=%+v err=%v", reused, err)
	}
	if raw, err := os.ReadFile(note); err != nil || string(raw) != "keep" {
		t.Fatalf("reuse disturbed work: %q %v", raw, err)
	}

	settingsPath, dirs, err := n.applySpaceClaudeLaunch(context.Background(), "claude", created.Path, "", nil)
	if err != nil {
		t.Fatalf("Claude Space settings: %v", err)
	}
	wantSpace := space
	if resolved, err := filepath.EvalSymlinks(space); err == nil {
		wantSpace = resolved
	}
	if len(dirs) != 1 || dirs[0] != wantSpace {
		t.Fatalf("additional dirs = %v, want %q", dirs, wantSpace)
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(raw, &settings); err != nil {
		t.Fatal(err)
	}
	excludes, _ := settings["claudeMdExcludes"].([]any)
	joined := strings.Builder{}
	for _, item := range excludes {
		joined.WriteString(item.(string))
		joined.WriteByte('\n')
	}
	for _, suffix := range []string{"CLAUDE.md", "AGENTS.md", filepath.Join(".claude", "**")} {
		if !strings.Contains(joined.String(), suffix) {
			t.Errorf("claudeMdExcludes lacks %q: %v", suffix, excludes)
		}
	}
	env, _ := settings["env"].(map[string]any)
	if env[categoriesEnv] != "health" {
		t.Errorf("PERSONA_CATEGORIES = %v, want health", env[categoriesEnv])
	}
	fastPath, err := n.claudeFastModeSettings(context.Background(), "claude", settingsPath, created.Path)
	if err != nil {
		t.Fatalf("fast mode settings: %v", err)
	}
	fastRaw, err := os.ReadFile(fastPath)
	if err != nil {
		t.Fatal(err)
	}
	var fast map[string]any
	if err := json.Unmarshal(fastRaw, &fast); err != nil {
		t.Fatal(err)
	}
	if fast["fastMode"] != true || fast["claudeMdExcludes"] == nil || fast["permissions"] == nil || fast["env"] == nil {
		t.Fatalf("fast-mode settings dropped Space isolation: %+v", fast)
	}
}

func TestSpaceWorkspaceRejectsForeignSpaceAndControlSubpaths(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".persona")
	own := filepath.Join(state, "tracks", "example-space")
	other := filepath.Join(state, "tracks", "other-space")
	for _, dir := range []string{own, other} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	n := &Node{home: home, dir: state}
	base := nodeproto.SpaceWorkspaceRequest{TodoID: "todo_space123", Slug: "example-space", SpaceDir: own, DryRun: true}
	for _, sub := range []string{".space/history", ".claude/settings.json", "CLAUDE.md", "AGENTS.md", "../private"} {
		req := base
		req.TargetSubpath = sub
		if _, err := n.prepareSpaceWorkspace(context.Background(), req); err == nil {
			t.Errorf("accepted forbidden target subpath %q", sub)
		}
	}
	foreign := base
	foreign.SpaceDir = other
	if _, err := n.prepareSpaceWorkspace(context.Background(), foreign); err == nil {
		t.Fatal("foreign Space directory was accepted")
	}
	for _, invalid := range []string{
		state,
		filepath.Join(state, "tracks"),
		filepath.Join(state, "profiles"),
		filepath.Join(state, "assistant"),
	} {
		if err := os.MkdirAll(invalid, 0o700); err != nil {
			t.Fatal(err)
		}
		foreign.SpaceDir = invalid
		if _, err := n.prepareSpaceWorkspace(context.Background(), foreign); err == nil {
			t.Fatalf("accepted non-Space data root %q", invalid)
		}
	}
}

func TestSpaceLaunchContextIgnoresForgedReceiptOutsideManagedTree(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".persona")
	project := filepath.Join(home, "project")
	if err := os.MkdirAll(filepath.Join(project, scratchMetaDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	fileID, err := localws.FileID(project)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(spaceWorkspaceReceipt{TodoID: "project", Slug: "example-space", Path: project,
		SpaceDir: filepath.Join(state, "tracks", "example-space"), FileID: fileID})
	if err := os.WriteFile(filepath.Join(project, scratchMetaDirName, "project.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{home: home, dir: state}
	settings, dirs, err := n.applySpaceClaudeLaunch(context.Background(), "claude", project, "", nil)
	if err != nil || settings != "" || len(dirs) != 0 {
		t.Fatalf("ordinary project accepted a forged Space receipt: settings=%q dirs=%v err=%v", settings, dirs, err)
	}
}

func TestSpaceWorkspaceSymlinkedHomeAndExternalSymlinkRejection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinked home test uses POSIX symlinks")
	}
	base := t.TempDir()
	realHome := filepath.Join(base, "real-home")
	realState := filepath.Join(realHome, ".persona")
	realSpace := filepath.Join(realState, "tracks", "example-space")
	if err := os.MkdirAll(realSpace, 0o700); err != nil {
		t.Fatal(err)
	}
	linkHome := filepath.Join(base, "link-home")
	if err := os.Symlink(realHome, linkHome); err != nil {
		t.Fatal(err)
	}
	linkState := filepath.Join(linkHome, ".persona")
	linkSpace := filepath.Join(linkState, "tracks", "example-space")

	n := &Node{home: linkHome, dir: linkState}
	req := nodeproto.SpaceWorkspaceRequest{
		TodoID: "todo_symhome1", Slug: "example-space", SpaceDir: linkSpace, TargetSubpath: "notes",
		Categories: []string{"finance"}, CategoriesKnown: true,
	}
	created, err := n.prepareSpaceWorkspace(context.Background(), req)
	if err != nil {
		t.Fatalf("prepare under symlinked home: %v", err)
	}
	wantVisible := filepath.Join(linkState, spaceWorkDirName, "example-space", "todo_symhome1")
	if created.Path != wantVisible {
		t.Fatalf("visible path = %q, want %q", created.Path, wantVisible)
	}

	settingsPath, dirs, err := n.applySpaceClaudeLaunch(context.Background(), "claude", created.Path, "", nil)
	if err != nil {
		t.Fatalf("applySpaceClaudeLaunch under symlinked home: %v", err)
	}
	wantSpace := realSpace
	if resolved, err := filepath.EvalSymlinks(realSpace); err == nil {
		wantSpace = resolved
	}
	if len(dirs) != 1 || dirs[0] != wantSpace {
		t.Fatalf("additional dirs = %v, want %q", dirs, wantSpace)
	}
	if settingsPath == "" {
		t.Fatal("expected generated Space settings file")
	}

	// An external symlink pointing into space-work must be rejected.
	externalLink := filepath.Join(linkHome, "outside-link")
	if err := os.Symlink(created.Path, externalLink); err != nil {
		t.Fatal(err)
	}
	if _, _, err := n.applySpaceClaudeLaunch(context.Background(), "claude", externalLink, "", nil); err == nil {
		t.Fatal("external symlink pointing into space-work was accepted")
	}

	// Replacing .persona-managed with a symlink to an external directory must also be rejected.
	metaDir := filepath.Join(realState, spaceWorkDirName, "example-space", scratchMetaDirName)
	forgedMeta := filepath.Join(base, "forged-meta")
	if err := os.Rename(metaDir, forgedMeta); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(forgedMeta, metaDir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := n.applySpaceClaudeLaunch(context.Background(), "claude", created.Path, "", nil); err == nil {
		t.Fatal("symlinked .persona-managed directory was accepted")
	}
}

func TestSpaceClaudeLaunchPreservesExternalAliasLauncherSettings(t *testing.T) {
	home := t.TempDir()
	state := filepath.Join(home, ".persona")
	space := filepath.Join(state, "tracks", "example-space")
	if err := os.MkdirAll(space, 0o700); err != nil {
		t.Fatal(err)
	}
	ownPath := filepath.Join(home, "custom-gateway.json")
	writeFile(t, ownPath, `{
		"env": {
			"ANTHROPIC_BASE_URL": "https://gateway.example.test",
			"ANTHROPIC_AUTH_TOKEN": "test-placeholder-token"
		},
		"permissions": {
			"allow": ["Read"],
			"additionalDirectories": ["/tmp/existing-dir"]
		},
		"claudeMdExcludes": ["/tmp/existing/CLAUDE.md"]
	}`)
	withLauncherSettings(t, map[string]string{"gateway-alias": ownPath})

	n := &Node{home: home, dir: state}
	created, err := n.prepareSpaceWorkspace(context.Background(), nodeproto.SpaceWorkspaceRequest{
		TodoID: "todo_alias1", Slug: "example-space", SpaceDir: space,
		Categories: []string{"health"}, CategoriesKnown: true,
	})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	settingsPath, dirs, err := n.applySpaceClaudeLaunch(context.Background(), "gateway-alias", created.Path, "", nil)
	if err != nil {
		t.Fatalf("applySpaceClaudeLaunch for external alias launcher: %v", err)
	}
	if !strings.HasSuffix(settingsPath, "gateway-alias-space-todo_alias1-settings.json") {
		t.Fatalf("settingsPath = %q, want gateway-alias-space-todo_alias1-settings.json", settingsPath)
	}
	wantSpace := space
	if resolved, err := filepath.EvalSymlinks(space); err == nil {
		wantSpace = resolved
	}
	if len(dirs) != 1 || dirs[0] != wantSpace {
		t.Fatalf("additional dirs = %v, want %q", dirs, wantSpace)
	}

	got := readSettings(t, settingsPath)
	env, _ := got["env"].(map[string]any)
	if env["ANTHROPIC_BASE_URL"] != "https://gateway.example.test" || env["ANTHROPIC_AUTH_TOKEN"] != "test-placeholder-token" {
		t.Fatalf("external launcher env credentials were dropped: %+v", env)
	}
	if env[categoriesEnv] != "health" {
		t.Fatalf("PERSONA_CATEGORIES = %v, want health", env[categoriesEnv])
	}

	perms, _ := got["permissions"].(map[string]any)
	allow := stringSlice(perms["allow"])
	if !slices.Contains(allow, "Read") {
		t.Fatalf("permissions.allow dropped external launcher entries: %v", allow)
	}
	addDirs := stringSlice(perms["additionalDirectories"])
	if !slices.Contains(addDirs, "/tmp/existing-dir") || !slices.Contains(addDirs, wantSpace) {
		t.Fatalf("permissions.additionalDirectories = %v, want existing dir and Space dir %q", addDirs, wantSpace)
	}
	deny := stringSlice(perms["deny"])
	for _, want := range []string{
		"Edit(" + filepath.Join(wantSpace, "CLAUDE.md") + ")",
		"Write(" + filepath.Join(wantSpace, "SPACE.md") + ")",
		"Edit(" + filepath.Join(wantSpace, ".agents", "**") + ")",
	} {
		if !slices.Contains(deny, want) {
			t.Errorf("permissions.deny lacks %q: %v", want, deny)
		}
	}

	excludes := stringSlice(got["claudeMdExcludes"])
	for _, want := range []string{
		"/tmp/existing/CLAUDE.md",
		filepath.Join(wantSpace, "CLAUDE.md"),
		filepath.Join(wantSpace, "SPACE.md"),
		filepath.Join(wantSpace, ".agents", "**"),
	} {
		if !slices.Contains(excludes, want) {
			t.Errorf("claudeMdExcludes lacks %q: %v", want, excludes)
		}
	}
}
