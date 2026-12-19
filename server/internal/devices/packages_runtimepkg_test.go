package devices

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/filehash"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/update"
)

// buildRuntimepkgStub builds a tiny Go program under <stub>/cmd/<program> that embeds dist/ via //go:embed all:dist.
// When withPackages is false, dist/ holds only README.md (matching a personad built without go generate ./internal/runtimepkg);
// when true, dist/ also holds index.json and a packed runtime part archive.
func buildRuntimepkgStub(t *testing.T, program, goos, goarch, version string, withPackages bool) string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go tool:", err)
	}
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "go.mod"), []byte("module example.com/stub\n\ngo 1.21\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	distDir := filepath.Join(src, "cmd", program, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(distDir, "README.md"), []byte("Generated: runtime packages\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if withPackages {
		const part = "antigravity-0123456789abcdef.tar.gz"
		if err := os.WriteFile(filepath.Join(distDir, part), []byte("packed-archive"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(distDir, "index.json"), []byte(`{"persona-antigravity-runtime":["`+part+`"]}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mainGo := `package main

import (
	"embed"
	"fmt"
	"os"
)

//go:embed all:dist
var embedded embed.FS

var version = "` + version + `"

func main() {
	entries, _ := embedded.ReadDir("dist")
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Printf("%s\nchannel release, build 202612070000\n", version)
		return
	}
	fmt.Println(version, len(entries))
}
`
	if err := os.WriteFile(filepath.Join(src, "cmd", program, "main.go"), []byte(mainGo), 0o644); err != nil {
		t.Fatal(err)
	}
	ext := ""
	if goos == "windows" {
		ext = ".exe"
	}
	out := filepath.Join(t.TempDir(), program+"-"+goos+"-"+goarch+ext)
	cmd := exec.Command(goBin, "build", "-buildvcs=false", "-trimpath", "-ldflags", "-s -w", "-o", out, "./cmd/"+program)
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOFLAGS=", "GOWORK=off", "GOOS="+goos, "GOARCH="+goarch)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s %s/%s: %v\n%s", program, goos, goarch, err, b)
	}
	return out
}

func TestRuntimePackagesGuardRejectsEmptyDistNodeBuilds(t *testing.T) {
	const hub = "0.11.0-202612070000"
	const targetOS, targetArch = "windows", "amd64"
	const pkgName = "personad-windows-amd64.exe"

	emptyBin := buildRuntimepkgStub(t, nodeproto.ProgramPersonad, targetOS, targetArch, hub, false)
	validBin := buildRuntimepkgStub(t, nodeproto.ProgramPersonad, targetOS, targetArch, hub, true)

	t.Run("PublishPackages refuses empty-dist personad without publishing partial files", func(t *testing.T) {
		stage, dst := t.TempDir(), t.TempDir()
		raw, err := os.ReadFile(emptyBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, pkgName), raw, 0o755); err != nil {
			t.Fatal(err)
		}
		err = update.PublishPackages(stage, dst, update.Build{Version: hub, Number: 202612070000, Commit: "abc123"}, nil)
		if err == nil || !strings.Contains(err.Error(), "built without go generate ./internal/runtimepkg") {
			t.Fatalf("PublishPackages(empty) = %v, want missing runtime packages error", err)
		}
		if entries, err := os.ReadDir(dst); err != nil || len(entries) != 0 {
			t.Fatalf("PublishPackages wrote files on failure: %v %v", entries, err)
		}
	})

	t.Run("PublishPackages accepts generated personad", func(t *testing.T) {
		stage, dst := t.TempDir(), t.TempDir()
		raw, err := os.ReadFile(validBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, pkgName), raw, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := update.PublishPackages(stage, dst, update.Build{Version: hub, Number: 202612070000, Commit: "abc123"}, nil); err != nil {
			t.Fatalf("PublishPackages(valid) = %v, want nil", err)
		}
	})

	t.Run("checkPackageBuild refuses empty-dist cross-platform personad and accepts generated one", func(t *testing.T) {
		pkg := nodePackage{
			Version: hub,
			Program: nodeproto.ProgramPersonad,
			goos:    targetOS,
			arch:    targetArch,
			edition: nodeproto.EditionFull,
		}
		err := checkPackageBuild(context.Background(), emptyBin, pkg)
		if err == nil || !strings.Contains(err.Error(), "built without go generate ./internal/runtimepkg") {
			t.Fatalf("checkPackageBuild(empty) = %v, want missing runtime packages error", err)
		}
		if err := checkPackageBuild(context.Background(), validBin, pkg); err != nil {
			t.Fatalf("checkPackageBuild(valid) = %v, want nil", err)
		}
	})

	t.Run("local bin/nodes lookup ignores empty-dist personad and uses valid build", func(t *testing.T) {
		d, _, _ := packageDevices(t, hub, "")
		dir := identity.NodeBinaryDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		rawEmpty, err := os.ReadFile(emptyBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pkgName), rawEmpty, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, pkgName+".version"), []byte(hub+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		info := proto.NodeInfo{OS: targetOS, Arch: targetArch, Program: nodeproto.ProgramPersonad, Edition: nodeproto.EditionFull}
		if got, err := d.nodePackageForInfo(context.Background(), info); err == nil {
			t.Fatalf("nodePackageForInfo accepted empty-dist local build: %+v", got)
		}

		// Replacing with a generated build succeeds once cache is bypassed with a fresh manager.
		d2, _, _ := packageDevices(t, hub, "")
		dir2 := identity.NodeBinaryDir()
		if err := os.MkdirAll(dir2, 0o755); err != nil {
			t.Fatal(err)
		}
		rawValid, err := os.ReadFile(validBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir2, pkgName), rawValid, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir2, pkgName+".version"), []byte(hub+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := d2.nodePackageForInfo(context.Background(), info); err != nil || got.Version != hub {
			t.Fatalf("nodePackageForInfo(valid) = %+v, %v", got, err)
		}
	})

	t.Run("checkPackageBuild also refuses empty-dist persona-node and developmentCached drops cached empty binary", func(t *testing.T) {
		emptyNode := buildRuntimepkgStub(t, nodeproto.ProgramPersonaNode, targetOS, targetArch, hub, false)
		validNode := buildRuntimepkgStub(t, nodeproto.ProgramPersonaNode, targetOS, targetArch, hub, true)
		pkg := nodePackage{
			Version: hub,
			Program: nodeproto.ProgramPersonaNode,
			goos:    targetOS,
			arch:    targetArch,
			edition: nodeproto.EditionFull,
		}
		if err := checkPackageBuild(context.Background(), emptyNode, pkg); err == nil ||
			!strings.Contains(err.Error(), "built without go generate ./internal/runtimepkg") {
			t.Fatalf("checkPackageBuild(empty persona-node) = %v, want missing runtime packages error", err)
		}
		if err := checkPackageBuild(context.Background(), validNode, pkg); err != nil {
			t.Fatalf("checkPackageBuild(valid persona-node) = %v, want nil", err)
		}

		// A previously cached empty-dist hub_package must not satisfy developmentCached.
		t.Setenv("PERSONA_HOME", t.TempDir())
		target := devicewire.DevelopmentTarget{Version: hub, Build: 202612070000, Commit: "abc123"}
		cachedPkg := nodePackage{
			Version:     hub,
			Program:     nodeproto.ProgramPersonad,
			goos:        targetOS,
			arch:        targetArch,
			edition:     nodeproto.EditionFull,
			development: &target,
			file:        update.File{Name: pkgName},
		}
		binPath, metaPath := developmentCache(cachedPkg)
		if err := os.MkdirAll(filepath.Dir(binPath), 0o700); err != nil {
			t.Fatal(err)
		}
		rawEmpty, err := os.ReadFile(emptyBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(binPath, rawEmpty, 0o755); err != nil {
			t.Fatal(err)
		}
		sum, err := filehash.SHA256(binPath)
		if err != nil {
			t.Fatal(err)
		}
		if err := update.Save(metaPath, developmentReceipt{Target: target, SHA256: sum, Source: sourceHub}); err != nil {
			t.Fatal(err)
		}
		if _, _, ok := developmentCached(cachedPkg, sum); ok {
			t.Fatal("developmentCached accepted cached empty-dist personad")
		}
	})
}
