package sandbox

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
)

func TestStrictResourceFilesV1AndV2(t *testing.T) {
	unit := "persona-ext-example.scope"
	cases := []struct {
		name, cg, mounts string
		files            map[string]string
	}{
		{"v1", "7:memory:/user/" + unit + "\n6:cpu,cpuacct:/user/" + unit, "1 0 0:1 / /memory rw - cgroup cgroup rw,memory\n2 0 0:2 / /cpu rw - cgroup cgroup rw,cpu,cpuacct", map[string]string{"/memory/user/" + unit + "/memory.limit_in_bytes": "134217728", "/memory/user/" + unit + "/memory.memsw.limit_in_bytes": "134217728", "/cpu/user/" + unit + "/cpu.cfs_quota_us": "20000", "/cpu/user/" + unit + "/cpu.cfs_period_us": "100000"}},
		{"v2", "0::/user/" + unit, "1 0 0:1 / /cg rw - cgroup2 cgroup rw", map[string]string{"/cg/user/" + unit + "/memory.max": "134217728", "/cg/user/" + unit + "/memory.swap.max": "0", "/cg/user/" + unit + "/cpu.max": "20000 100000"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			read := func(p string) ([]byte, error) {
				v, ok := tc.files[p]
				if !ok {
					return nil, os.ErrNotExist
				}
				return []byte(v), nil
			}
			if err := verifyResourceFiles(tc.cg, tc.mounts, 128, 20, unit, read); err != nil {
				t.Fatal(err)
			}
			if err := verifyResourceFiles(strings.ReplaceAll(tc.cg, unit, "shared.scope"), tc.mounts, 128, 20, unit, read); err == nil {
				t.Fatal("accepted shared controller membership")
			}
			for p, v := range tc.files {
				tc.files[p] = "max"
				if err := verifyResourceFiles(tc.cg, tc.mounts, 128, 20, unit, read); err == nil {
					t.Errorf("accepted unenforced %s", p)
				}
				tc.files[p] = v
			}
			if err := verifyResourceFiles(tc.cg, "", 128, 20, unit, read); err == nil {
				t.Fatal("accepted missing controllers")
			}
		})
	}
}

func TestStrictResourceFilesMultiMountAndHybrid(t *testing.T) {
	unit := "persona-ext-example.scope"
	v2Files := map[string]string{
		"/sys/fs/cgroup/user/" + unit + "/memory.max":      "134217728",
		"/sys/fs/cgroup/user/" + unit + "/memory.swap.max": "0",
		"/sys/fs/cgroup/user/" + unit + "/cpu.max":         "20000 100000",
	}
	v1Files := map[string]string{
		"/sys/fs/cgroup/memory/user/" + unit + "/memory.limit_in_bytes":       "134217728",
		"/sys/fs/cgroup/memory/user/" + unit + "/memory.memsw.limit_in_bytes": "134217728",
		"/sys/fs/cgroup/cpu/user/" + unit + "/cpu.cfs_quota_us":               "20000",
		"/sys/fs/cgroup/cpu/user/" + unit + "/cpu.cfs_period_us":              "100000",
	}
	reader := func(files map[string]string) func(string) ([]byte, error) {
		return func(p string) ([]byte, error) {
			v, ok := files[p]
			if !ok {
				return nil, os.ErrNotExist
			}
			return []byte(v), nil
		}
	}

	t.Run("v2 mount listed after container bind mount", func(t *testing.T) {
		cg := "0::/user/" + unit
		mounts := strings.Join([]string{
			"30 20 0:28 /docker/abc /var/lib/docker/cgroup rw - cgroup2 cgroup rw",
			"31 20 0:28 / /sys/fs/cgroup rw - cgroup2 cgroup rw",
		}, "\n")
		if err := verifyResourceFiles(cg, mounts, 128, 20, unit, reader(v2Files)); err != nil {
			t.Fatalf("unexpected error with preceding unrelated cgroup2 mount: %v", err)
		}
		onlyOutside := "30 20 0:28 /docker/abc /var/lib/docker/cgroup rw - cgroup2 cgroup rw"
		if err := verifyResourceFiles(cg, onlyOutside, 128, 20, unit, reader(v2Files)); err == nil {
			t.Fatal("accepted cgroup outside all mounts")
		}
	})

	t.Run("v1 mounts listed after container bind mounts", func(t *testing.T) {
		cg := "7:memory:/user/" + unit + "\n6:cpu,cpuacct:/user/" + unit
		mounts := strings.Join([]string{
			"30 20 0:28 /docker/abc /var/lib/docker/memory rw - cgroup cgroup rw,memory",
			"31 20 0:28 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory",
			"32 20 0:29 /docker/abc /var/lib/docker/cpu rw - cgroup cgroup rw,cpu,cpuacct",
			"33 20 0:29 / /sys/fs/cgroup/cpu rw - cgroup cgroup rw,cpu,cpuacct",
		}, "\n")
		if err := verifyResourceFiles(cg, mounts, 128, 20, unit, reader(v1Files)); err != nil {
			t.Fatalf("unexpected error with preceding unrelated v1 mounts: %v", err)
		}
	})

	t.Run("hybrid v1 controllers alongside v2 unified hierarchy", func(t *testing.T) {
		cg := strings.Join([]string{
			"8:memory:/user/" + unit,
			"7:cpu,cpuacct:/user/" + unit,
			"0::/user/" + unit,
		}, "\n")
		mounts := strings.Join([]string{
			"30 20 0:27 / /sys/fs/cgroup/unified rw - cgroup2 cgroup2 rw",
			"31 20 0:28 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory",
			"32 20 0:29 / /sys/fs/cgroup/cpu rw - cgroup cgroup rw,cpu,cpuacct",
		}, "\n")
		if err := verifyResourceFiles(cg, mounts, 128, 20, unit, reader(v1Files)); err != nil {
			t.Fatalf("unexpected error on hybrid host: %v", err)
		}
		sharedMem := strings.Replace(cg, "8:memory:/user/"+unit, "8:memory:/user/shared.scope", 1)
		if err := verifyResourceFiles(sharedMem, mounts, 128, 20, unit, reader(v1Files)); err == nil {
			t.Fatal("accepted shared v1 memory controller on hybrid host")
		}
	})

	t.Run("partial hybrid memory on v1 and cpu on v2", func(t *testing.T) {
		cg := "8:memory:/user/" + unit + "\n0::/user/" + unit
		mounts := strings.Join([]string{
			"30 20 0:27 / /sys/fs/cgroup rw - cgroup2 cgroup2 rw",
			"31 20 0:28 / /sys/fs/cgroup/memory rw - cgroup cgroup rw,memory",
		}, "\n")
		mixed := map[string]string{
			"/sys/fs/cgroup/memory/user/" + unit + "/memory.limit_in_bytes":       "134217728",
			"/sys/fs/cgroup/memory/user/" + unit + "/memory.memsw.limit_in_bytes": "134217728",
			"/sys/fs/cgroup/user/" + unit + "/cpu.max":                            "20000 100000",
		}
		if err := verifyResourceFiles(cg, mounts, 128, 20, unit, reader(mixed)); err != nil {
			t.Fatalf("unexpected error on partial hybrid host: %v", err)
		}
	})
}

func TestStrictSandboxMountsAreNarrow(t *testing.T) {
	args := linuxSetup(Plan{Strict: true, Self: "/trusted/self", ProxySocket: "/own/proxy.sock", ReadOnly: []Mount{{Source: "/pinned/deno", Target: "/runtime/deno"}, {Source: "/own/bundle.mjs", Target: "/extension/bundle.mjs"}}})
	joined := strings.Join(args, " ")
	for _, bad := range []string{"--ro-bind-try /usr", "--ro-bind-try /etc", "--bind /own", "--unshare-user-try"} {
		if strings.Contains(joined, bad) {
			t.Fatal(joined)
		}
	}
	if !strings.Contains(joined, "--unshare-net") || !strings.Contains(joined, "--remount-ro /") {
		t.Fatal(joined)
	}
}

func TestStrictEnforcementForReal(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := ProbeStrict(self); err != nil {
		t.Skipf("UNAVAILABLE: full sandbox/resource acceptance blocked: %v", err)
	}
	t.Log("VERIFIED: actual namespaces, read-only mounts, independent kernel memory/swap/CPU controls")
}
func TestResourceCheckFailsBeforeGuest(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "not-started")
	if code := Run([]string{"--resource-check", "128", "20", "persona-ext-nonexistent.scope", "--", "/bin/sh", "-c", "touch " + sentinel}, os.Stderr); code == 0 {
		t.Fatal("accepted unrelated scope")
	}
	if _, err := os.Stat(sentinel); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("guest started before resource verification")
	}
}

func TestResourceCheckHelper(t *testing.T) {
	mode := os.Getenv("PERSONA_RESOURCE_CHECK_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "child-exit-42":
		os.Exit(42)
	case "child-sigkill":
		p, err := os.FindProcess(os.Getpid())
		if err != nil {
			os.Exit(2)
		}
		_ = p.Signal(os.Kill)
		select {}
	case "child-trap-sigterm":
		sigs := make(chan os.Signal, 1)
		signal.Notify(sigs, syscall.SIGTERM)
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			os.Exit(99)
		}()
		if _, err := os.Stdout.WriteString("ready\n"); err != nil {
			os.Exit(2)
		}
		<-sigs
		os.Exit(55)
	case "wrapper-sigterm":
		if err := os.Setenv("PERSONA_RESOURCE_CHECK_HELPER", "child-trap-sigterm"); err != nil {
			os.Exit(2)
		}
		verifyResources = func(int, int, string) error { return nil }
		code := Run([]string{
			"--resource-check", "128", "20", "persona-ext-example.scope", "--",
			os.Args[0], "-test.run=^TestResourceCheckHelper$",
		}, io.Discard)
		os.Exit(code)
	}
}

func TestResourceCheckPropagatesExitAndSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix wait status and signal forwarding required")
	}
	oldVerify := verifyResources
	verifyResources = func(int, int, string) error { return nil }
	t.Cleanup(func() { verifyResources = oldVerify })

	t.Run("child exit code", func(t *testing.T) {
		t.Setenv("PERSONA_RESOURCE_CHECK_HELPER", "child-exit-42")
		got := Run([]string{
			"--resource-check", "128", "20", "persona-ext-example.scope", "--",
			os.Args[0], "-test.run=^TestResourceCheckHelper$",
		}, io.Discard)
		if got != 42 {
			t.Fatalf("Run exit code = %d, want 42", got)
		}
	})

	t.Run("child killed by SIGKILL", func(t *testing.T) {
		t.Setenv("PERSONA_RESOURCE_CHECK_HELPER", "child-sigkill")
		got := Run([]string{
			"--resource-check", "128", "20", "persona-ext-example.scope", "--",
			os.Args[0], "-test.run=^TestResourceCheckHelper$",
		}, io.Discard)
		want := 128 + int(syscall.SIGKILL)
		if got != want {
			t.Fatalf("Run exit code = %d, want %d (128+SIGKILL)", got, want)
		}
	})

	t.Run("missing executable", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "does-not-exist")
		got := Run([]string{"--resource-check", "128", "20", "persona-ext-example.scope", "--", missing}, io.Discard)
		if got != 127 {
			t.Fatalf("Run exit code = %d, want 127", got)
		}
	})

	t.Run("forwards SIGTERM to child", func(t *testing.T) {
		stdinR, stdinW, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestResourceCheckHelper$")
		cmd.Stdin = stdinR
		cmd.Env = []string{
			"PATH=/usr/bin:/bin",
			"TMPDIR=" + t.TempDir(),
			"PERSONA_RESOURCE_CHECK_HELPER=wrapper-sigterm",
		}
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = stdinR.Close()
			_ = stdinW.Close()
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			_ = stdinR.Close()
			_ = stdinW.Close()
			t.Fatal(err)
		}
		_ = stdinR.Close()
		t.Cleanup(func() {
			_ = stdinW.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})

		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil || strings.TrimSpace(line) != "ready" {
			t.Fatalf("reading child readiness = %q (%v), want ready", line, err)
		}

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signaling wrapper: %v", err)
		}
		waitErr := cmd.Wait()
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) || exitErr.ExitCode() != 55 {
			t.Fatalf("wrapper waitErr = %v (code %d), want exit code 55", waitErr, cmd.ProcessState.ExitCode())
		}
	})
}
