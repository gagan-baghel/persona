//go:build !assistant_shard || assistant_repo_pr

package devupdate

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/idleness"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/update"
	"github.com/nwverse/persona/server/internal/update/updatetest"
)

func TestPublishedManagerFollowsVerifiedPackageAfterLocalRedeploy(t *testing.T) {
	t.Setenv("PERSONA_HOME", t.TempDir())
	target := devicewire.PublishedBuild(strings.Repeat("b", 40), "v2-example", 202611270123)
	platform := runtime.GOOS + "-" + runtime.GOARCH
	const program = "persona-manager"
	version := fmt.Sprintf("%s\nchannel release, build %d\n", target.Version, target.Build)
	bin := updatetest.CoreProgramSource(t, program, runtime.GOOS, runtime.GOARCH,
		fmt.Sprintf(`package main
import ("fmt"; "os")
func main() {
	if len(os.Args)==6 && os.Args[3]=="check-chain" {
		proof:=os.Getenv("PERSONA_TEST_CHAIN_PROOF")
		if proof=="unsupported" { os.Exit(2) }
		fmt.Print(proof)
		return
	}
	fmt.Print(%q)
}`, version))
	body, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	name := update.PackageName(program, platform)
	file := update.File{Name: name, Size: int64(len(body)), SHA256: digest, BinarySHA256: digest}
	manifest := update.Manifest{Version: target.Version, Build: target.Build, Commit: target.Commit, Edition: nodeproto.EditionCore.Marker(),
		Programs:     map[string]map[string]update.File{program: {platform: file}},
		Files:        map[string]update.File{platform: {Name: update.PackageName("personad", platform)}},
		HubPreflight: json.RawMessage(`{"format":1,"manager_from_generation":2}`)}
	var tampered, wrongEdition atomic.Bool
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture" {
			http.Error(w, "missing binding", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case target.Packages + "/manifest.json":
			m := manifest
			if wrongEdition.Load() {
				m.Edition = ""
			}
			_ = json.NewEncoder(w).Encode(m)
		case target.Packages + "/" + name:
			if tampered.Load() {
				_, _ = w.Write(bytes.Repeat([]byte("a"), len(body)))
			} else {
				_, _ = w.Write(body)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d := devices.New(devices.Options{Edition: nodeproto.EditionCore, PackageHub: func() *bus.Client {
		return &bus.Client{Hub: srv.URL, HTTPClient: srv.Client(), Token: "fixture"}
	}})
	d.Configure(devicewire.Config{HubVersion: target.Version, PublishedTarget: &target, ManagerFromGeneration: 2})
	if !d.ManagerPackagePreferred("previous") || d.ManagerPackagePreferred(target.Version) {
		t.Fatal("the declared predecessor should schedule only a different Manager build")
	}
	dir := t.TempDir()
	idle := func(context.Context) idleness.Report { return idleness.Report{} }
	if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, nil, nil, nil); image != nil || err != nil {
		t.Fatalf("auto-update opted out: %v, %v", image, err)
	}
	localRedeploy := func(bool) bool { return true }
	wrongEdition.Store(true)
	if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, localRedeploy, nil, nil); image != nil || err == nil || !strings.Contains(err.Error(), "edition") {
		t.Fatalf("full index served to a Core Manager: %v, %v", image, err)
	}
	wrongEdition.Store(false)
	tampered.Store(true)
	if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, localRedeploy, nil, nil); image != nil || err == nil {
		t.Fatalf("tampered package: %v, %v", image, err)
	}
	tampered.Store(false)
	image, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, localRedeploy, nil, nil)
	if err != nil || image == nil || image.Target != target || image.SHA256 != digest || image.FromGeneration != 2 {
		t.Fatalf("verified package after local Redeploy: %v, %v", image, err)
	}
	t.Run("standalone chain", func(t *testing.T) {
		base := os.Getenv(dbtest.Env)
		if base == "" {
			t.Skip("requires a disposable PostgreSQL cluster")
		}
		raw, drop, err := dbtest.Own(t.Context(), base)
		if err != nil {
			t.Fatal(err)
		}
		defer drop()
		if raw == base {
			t.Skip("requires an isolated database")
		}
		active, err := db.Open(t.Context(), raw, db.ManagerSet)
		if err != nil {
			t.Fatal(err)
		}
		defer active.Close()
		identity, err := active.Identity(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		proof := fmt.Sprintf(`{"format":1,"checked_chain":true,"manager":{"part":"manager","identity":%q,"from_generation":1,"to_generation":3}}`, identity)
		for _, tc := range []struct{ name, launcher, proof string }{
			{"legacy candidate", "service/1/a", "unsupported"},
			{"no proof", "service/1/a", `{"format":1}`},
			{"legacy launcher", "", proof},
			{"replaced launcher", "service/2/b", proof},
			{"matched launcher", "service/1/a", proof},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				store := filepath.Join(dir, "update", "development-manager")
				if err := os.MkdirAll(store, 0700); err != nil {
					t.Fatal(err)
				}
				if err := update.Save(filepath.Join(store, "state.json"), map[string]string{"launcher": "service/1/a"}); err != nil {
					t.Fatal(err)
				}
				if err := update.Save(filepath.Join(dir, "manager.json"), map[string]string{"database_url": raw}); err != nil {
					t.Fatal(err)
				}
				t.Setenv("PERSONA_DEVELOPMENT_MANAGER_WORKER", filepath.Join(store, "worker-fixture"))
				t.Setenv("PERSONA_MANAGER_CHAIN_LAUNCHER", tc.launcher)
				t.Setenv("PERSONA_TEST_CHAIN_PROOF", tc.proof)
				got, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, localRedeploy, active, nil)
				if tc.name != "matched launcher" {
					if got != nil || err == nil || !strings.Contains(err.Error(), "bridge release") {
						t.Fatalf("unsafe worker handoff: %v, %v", got, err)
					}
				} else if err != nil || got == nil || !got.CheckedChain || got.FromGeneration != 2 || got.ActiveDatabase != identity {
					t.Fatalf("missing verified Manager handoff: %+v, %v", got, err)
				}
			})
		}
	})
}

func TestDevelopmentManagerChecksPolicyActivityAndConfirmedTarget(t *testing.T) {
	target := devicewire.DevelopmentBuild(strings.Repeat("a", 40), "web-dev-aaaaaaaaaaaa-202611230913", 202611230913)
	platform := runtime.GOOS + "-" + runtime.GOARCH
	for _, program := range []string{"persona-manager", "personad"} {
		t.Run(program, func(t *testing.T) {
			t.Setenv("PERSONA_HOME", t.TempDir())
			versionOutput := fmt.Sprintf("%s\nchannel release, build %d\n", target.Version, target.Build)
			bin := updatetest.ProgramSource(t, program, runtime.GOOS, runtime.GOARCH,
				fmt.Sprintf("package main\nimport \"fmt\"\nfunc main(){fmt.Print(%q)}\n", versionOutput))
			raw, err := os.ReadFile(bin)
			if err != nil {
				t.Fatal(err)
			}
			var data bytes.Buffer
			zw := gzip.NewWriter(&data)
			if _, err = zw.Write(raw); err != nil {
				t.Fatal(err)
			}
			if err = zw.Close(); err != nil {
				t.Fatal(err)
			}
			name := program + "-" + platform
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			f := update.File{Name: name + ".gz", Size: int64(data.Len()), SHA256: fmt.Sprintf("%x", sha256.Sum256(data.Bytes())), BinarySHA256: fmt.Sprintf("%x", sha256.Sum256(raw))}
			m := update.Manifest{Version: target.Version, Commit: target.Commit, Build: target.Build, Files: map[string]update.File{platform: f}}
			if program == "persona-manager" {
				m.Programs = map[string]map[string]update.File{program: {platform: f}}
			}
			var requests atomic.Int32
			var gone atomic.Bool
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("Authorization") != "Bearer fixture" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if gone.Load() {
					w.WriteHeader(http.StatusGone)
					return
				}
				switch r.URL.Path {
				case target.Packages + "/manifest.json":
					_ = json.NewEncoder(w).Encode(m)
				case target.Packages + "/" + f.Name:
					_, _ = w.Write(data.Bytes())
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			binding := &bus.Client{Hub: srv.URL, HTTPClient: srv.Client(), Token: "fixture"}
			d := devices.New(devices.Options{PackageHub: func() *bus.Client { return binding }})
			cfg := devicewire.Config{HubVersion: target.Version, DevelopmentTarget: &target}
			d.Configure(cfg)
			dir := t.TempDir()
			idle := func(context.Context) idleness.Report { return idleness.Report{} }
			if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, nil, nil, nil); image != nil || err != nil {
				t.Fatal("disabled fleet updates", image, err)
			}
			cfg.AutoUpdateNodes = true
			d.Configure(cfg)
			var held []idleness.Report
			busy := func(context.Context) idleness.Report { return blockedBy(idleness.HubRequest, "active") }
			if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, busy, nil, nil, func(r idleness.Report) { held = append(held, r) }); image != nil || err != nil || requests.Load() != 0 {
				t.Fatal("busy manager fetched a program", err)
			}
			// The refusal reason is kept, not dropped: held got the report with its code and sentence.
			if len(held) != 1 || held[0].Reason() != "active" || held[0].Blockers()[0].Code() != idleness.HubRequest {
				t.Fatalf("busy manager's reason was dropped: %+v", held)
			}
			checks := 0
			if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, func(context.Context) idleness.Report {
				checks++
				return idleWhen(checks == 1)
			}, nil, nil, nil); err != nil || image != nil || checks != 2 {
				t.Fatal("manager became busy during download", err, checks)
			}
			checks = 0
			if image, err := prepareDevelopmentManager(t.Context(), dir, target, d, func(context.Context) idleness.Report {
				checks++
				if checks == 2 {
					gone.Store(true)
				}
				return idleness.Report{}
			}, nil, nil, nil); err == nil || image != nil {
				t.Fatal("withdrawn target restarted after an idle wait", err)
			}
			gone.Store(false)
			image, err := prepareDevelopmentManager(t.Context(), dir, target, d, idle, nil, nil, nil)
			if err != nil || image == nil || image.Target != target || image.SHA256 != f.BinarySHA256 {
				t.Fatal("confirmed idle manager could not stage its program", image, err)
			}
		})
	}
}

// blockedBy is an idle report with one blocker, for tests.
func blockedBy(code idleness.Code, message string) idleness.Report {
	var r idleness.Report
	r.Add(code, 1, message)
	return r
}

// idleWhen is an idle report that is idle when ok.
func idleWhen(ok bool) idleness.Report {
	if ok {
		return idleness.Report{}
	}
	return blockedBy(idleness.HubRequest, "busy")
}
