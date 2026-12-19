package extsignal

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var signalNow = time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

func writeSignalJSON(t *testing.T, dir, name string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func heavyDoc(sampleUnix int64, jobs ...any) map[string]any {
	return map[string]any{"sample_unix": sampleUnix, "jobs": jobs}
}

func TestHeavyRampAndRealizedReserve(t *testing.T) {
	started := func(age time.Duration) int64 { return signalNow.Add(-age).Unix() }
	cases := []struct {
		name string
		job  map[string]any
		want int64
	}{
		{"start reserves full peak", map[string]any{"state": "running", "started_unix": started(0), "peak_bytes": 8 << 30}, 8 << 30},
		{"half ramp", map[string]any{"started_unix": started(45 * time.Second), "peak_bytes": 8 << 30}, 4 << 30},
		{"fully ramped", map[string]any{"started_unix": started(91 * time.Second), "peak_bytes": 8 << 30}, 0},
		{"realized subtracts directly", map[string]any{"started_unix": started(0), "peak_bytes": 8 << 30, "current_memory_bytes": 2 << 30}, 6 << 30},
		{"static zero realized decays with ramp", map[string]any{"started_unix": started(45 * time.Second), "peak_bytes": 8 << 30, "realized_bytes": 0}, 4 << 30},
		{"realized at peak", map[string]any{"started_unix": started(0), "peak_bytes": 8 << 30, "realized_memory_bytes": 8 << 30}, 0},
		{"completed ignored", map[string]any{"state": "completed", "started_unix": started(0), "peak_bytes": 8 << 30}, 0},
		{"unknown state ignored", map[string]any{"state": "queued", "started_unix": started(0), "peak_bytes": 8 << 30}, 0},
		{"missing start ignored", map[string]any{"peak_bytes": 8 << 30}, 0},
		{"far future start fails open", map[string]any{"started_unix": signalNow.Add(24 * time.Hour).Unix(), "peak_bytes": 8 << 30}, 0},
		{"millisecond timestamp fails open", map[string]any{"started_unix": signalNow.UnixMilli(), "peak_bytes": 8 << 30}, 0},
		{"small clock skew still reserves", map[string]any{"started_unix": signalNow.Add(30 * time.Second).Unix(), "peak_bytes": 8 << 30}, 8 << 30},
		{"max int64 peak at start does not overflow float conversion", map[string]any{"started_unix": started(0), "peak_bytes": math.MaxInt64}, math.MaxInt64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := writeSignalJSON(t, dir, "heavy.json", heavyDoc(signalNow.Unix(), tc.job))
			got := sample(fileConfig{Version: 1, HeavyJobsPath: path}, signalNow)
			if got == nil || !got.HeavyPresent || got.HeavyReservedBytes != tc.want {
				t.Fatalf("heavy report = %+v, want present reserve %d", got, tc.want)
			}
		})
	}
}

func TestHeavyDeduplicatesJobID(t *testing.T) {
	dir := t.TempDir()
	job := map[string]any{"id": "compile-1", "started_unix": signalNow.Unix(), "peak_bytes": 4 << 30}
	path := writeSignalJSON(t, dir, "heavy.json", heavyDoc(signalNow.Unix(), job, job))
	got := sample(fileConfig{HeavyJobsPath: path}, signalNow)
	if got.HeavyReservedBytes != 4<<30 {
		t.Fatalf("duplicate jobs reserved %d, want 4GiB", got.HeavyReservedBytes)
	}
}

func TestHostReportCarriesRawSampleAndTime(t *testing.T) {
	dir := t.TempDir()
	path := writeSignalJSON(t, dir, "host.json", map[string]any{
		"sample_unix": signalNow.Add(-time.Minute).Unix(), "mem_available_bytes": 2 << 30})
	got := sample(fileConfig{HostMemoryPath: path}, signalNow)
	if got == nil || !got.HostPresent || got.HostAvailableBytes != 2<<30 ||
		got.HostSampleUnix != signalNow.Add(-time.Minute).Unix() {
		t.Fatalf("host report = %+v", got)
	}
}

func TestMissingInvalidAndFutureDocumentsAreAbsent(t *testing.T) {
	dir := t.TempDir()
	if got := sample(fileConfig{HeavyJobsPath: filepath.Join(dir, "absent.json"),
		HostMemoryPath: filepath.Join(dir, "absent-host.json")}, signalNow); got != nil {
		t.Fatalf("missing files produced %+v", got)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte("{bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sample(fileConfig{HeavyJobsPath: bad}, signalNow); got != nil {
		t.Fatalf("malformed file produced %+v", got)
	}
	future := writeSignalJSON(t, dir, "future.json", map[string]any{
		"sample_unix": signalNow.Add(time.Hour).Unix(), "available_bytes": 1})
	if got := sample(fileConfig{HostMemoryPath: future}, signalNow); got != nil {
		t.Fatalf("future host sample produced %+v", got)
	}

	for _, value := range []int64{0, -1} {
		explicit := writeSignalJSON(t, dir, "explicit-zero.json", map[string]any{
			"sample_unix": value, "available_bytes": 1})
		if err := os.Chtimes(explicit, signalNow, signalNow); err != nil {
			t.Fatal(err)
		}
		if got := sample(fileConfig{HostMemoryPath: explicit}, signalNow); got != nil {
			t.Fatalf("explicit sample_unix=%d fell back to mtime: %+v", value, got)
		}
	}
}

func TestEnvironmentConfigOptInAndValidation(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(ConfigEnv, "")
	if got := SampleFromEnvironment(signalNow); got != nil {
		t.Fatalf("disabled environment produced %+v", got)
	}
	heavy := writeSignalJSON(t, dir, "heavy.json", heavyDoc(signalNow.Unix()))
	config := writeSignalJSON(t, dir, "node-signals.json", map[string]any{
		"version": 1, "heavy_jobs_path": heavy})
	t.Setenv(ConfigEnv, config)
	if got := SampleFromEnvironment(signalNow); got == nil || !got.HeavyPresent {
		t.Fatalf("valid environment config produced %+v", got)
	}
	relative := writeSignalJSON(t, dir, "relative-path.json", map[string]any{
		"version": 1, "heavy_jobs_path": "relative.json"})
	t.Setenv(ConfigEnv, relative)
	if got := SampleFromEnvironment(signalNow); got != nil {
		t.Fatalf("relative signal path accepted: %+v", got)
	}
	t.Setenv(ConfigEnv, config)
	if err := os.WriteFile(config, []byte(`{"version":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := SampleFromEnvironment(signalNow); got != nil {
		t.Fatalf("unsupported config version produced %+v", got)
	}
}

func TestReadOpenDocumentUsesHandleStat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	want, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	data, modTime, ok := readOpenDocument(f)
	if !ok || string(data) != `{}` || !modTime.Equal(want.ModTime()) {
		t.Fatalf("readOpenDocument = %q/%v/%v, want handle mtime %v", data, modTime, ok, want.ModTime())
	}
}

func TestConcurrentSamples(t *testing.T) {
	dir := t.TempDir()
	heavy := writeSignalJSON(t, dir, "heavy.json", heavyDoc(signalNow.Unix(),
		map[string]any{"started_unix": signalNow.Unix(), "peak_bytes": 4 << 30}))
	host := writeSignalJSON(t, dir, "host.json", map[string]any{
		"sample_unix": signalNow.Unix(), "available_bytes": 1 << 30})
	cfg := fileConfig{HeavyJobsPath: heavy, HostMemoryPath: host}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 30; j++ {
				got := sample(cfg, signalNow)
				if got == nil || got.HeavyReservedBytes != 4<<30 || got.HostAvailableBytes != 1<<30 {
					t.Errorf("bad concurrent report: %+v", got)
					return
				}
			}
		}()
	}
	wg.Wait()
}
