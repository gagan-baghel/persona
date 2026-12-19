// Package extsignal reads the optional, node-local external memory signals during the regular resource sample.
// The Hub never opens these paths: a working computer's files stay on that computer, and only a small summary travels
// with MetricSample. Missing, invalid, unreadable and future-dated inputs are absent from the report so the Hub fails
// open. The node-local JSON file named by PERSONA_EXTERNAL_SIGNAL_CONFIG is trusted operator configuration (version 1):
//
//	{"version":1,"heavy_jobs_path":"/run/persona/heavy-jobs.json",
//	 "heavy_jobs_ramp_seconds":90,"host_memory_path":"/run/persona/host-memory.json"}
//
//persona:layer library
package extsignal

import (
	"encoding/json"
	"io"
	"math"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/proto"
)

// ConfigEnv names the node-local JSON configuration file. Empty disables both signals.
const ConfigEnv = "PERSONA_EXTERNAL_SIGNAL_CONFIG"

const (
	defaultRamp    = 90 * time.Second
	maxDocument    = 1 << 20
	futureSkew     = 60 * time.Second
	maxRampSeconds = 86400
)

type fileConfig struct {
	Version              int    `json:"version"`
	HeavyJobsPath        string `json:"heavy_jobs_path"`
	HeavyJobsRampSeconds int    `json:"heavy_jobs_ramp_seconds"`
	HostMemoryPath       string `json:"host_memory_path"`
}

// SampleFromEnvironment reads the trusted node config and both signal files. It performs no logging and keeps no
// process state; an invalid config or any individual document simply omits that part of the report.
func SampleFromEnvironment(now time.Time) *proto.ExternalSignalSample {
	path := strings.TrimSpace(os.Getenv(ConfigEnv))
	if path == "" {
		return nil
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return nil
	}
	return sample(cfg, now)
}

func loadConfig(path string) (fileConfig, error) {
	var cfg fileConfig
	data, _, ok := readDocument(path)
	if !ok || json.Unmarshal(data, &cfg) != nil {
		return cfg, os.ErrInvalid
	}
	if cfg.Version != 1 || !optionalAbsolutePath(cfg.HeavyJobsPath) || !optionalAbsolutePath(cfg.HostMemoryPath) {
		return cfg, os.ErrInvalid
	}
	if cfg.HeavyJobsRampSeconds < 0 || cfg.HeavyJobsRampSeconds > maxRampSeconds {
		return cfg, os.ErrInvalid
	}
	return cfg, nil
}

func optionalAbsolutePath(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return true
	}
	if strings.ContainsFunc(path, unicode.IsControl) {
		return false
	}
	drive := len(path) >= 3 && path[1] == ':' && (path[2] == '/' || path[2] == '\\') &&
		(path[0] >= 'A' && path[0] <= 'Z' || path[0] >= 'a' && path[0] <= 'z')
	unc := strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//")
	if !strings.HasPrefix(path, "/") && !unc && !drive {
		return false
	}
	for _, part := range strings.Split(strings.ReplaceAll(path, `\`, "/"), "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func sample(cfg fileConfig, now time.Time) *proto.ExternalSignalSample {
	if now.IsZero() {
		now = time.Now()
	}
	out := &proto.ExternalSignalSample{}
	if path := strings.TrimSpace(cfg.HeavyJobsPath); path != "" {
		if reserved, sampled, ok := readHeavy(path, cfg.HeavyJobsRampSeconds, now); ok {
			out.HeavyPresent = true
			out.HeavyReservedBytes = reserved
			out.HeavySampleUnix = sampled.Unix()
		}
	}
	if path := strings.TrimSpace(cfg.HostMemoryPath); path != "" {
		if available, sampled, ok := readHost(path, now); ok {
			out.HostPresent = true
			out.HostAvailableBytes = available
			out.HostSampleUnix = sampled.Unix()
		}
	}
	if !out.HeavyPresent && !out.HostPresent {
		return nil
	}
	return out
}

type sampleTime struct {
	SampleUnix    *int64 `json:"sample_unix"`
	TimestampUnix *int64 `json:"timestamp_unix"`
	UpdatedUnix   *int64 `json:"updated_unix"`
	SampleAt      string `json:"sample_at"`
	UpdatedAt     string `json:"updated_at"`
	Timestamp     string `json:"timestamp"`
}

func (s sampleTime) resolve(fallback time.Time) (time.Time, bool) {
	// The first explicitly present Unix field wins: zero or negative is invalid, not "absent" and never falls back
	// to a fresh file mtime. Only a field omitted from the JSON lets the next one (or mtime) supply the time.
	for _, unix := range []*int64{s.SampleUnix, s.TimestampUnix, s.UpdatedUnix} {
		if unix != nil {
			if *unix <= 0 {
				return time.Time{}, false
			}
			return time.Unix(*unix, 0), true
		}
	}
	for _, value := range []string{s.SampleAt, s.UpdatedAt, s.Timestamp} {
		if text := strings.TrimSpace(value); text != "" {
			t, err := time.Parse(time.RFC3339Nano, text)
			return t, err == nil
		}
	}
	return fallback, true
}

func readJSON(path string, dst any) (time.Time, bool) {
	data, modTime, ok := readDocument(path)
	if !ok || json.Unmarshal(data, dst) != nil {
		return time.Time{}, false
	}
	return modTime, true
}

func readDocument(path string) ([]byte, time.Time, bool) {
	// Avoid blocking on an obvious FIFO before open; the opened handle's metadata below is authoritative.
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		return nil, time.Time{}, false
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	defer f.Close()
	return readOpenDocument(f)
}

func readOpenDocument(f *os.File) ([]byte, time.Time, bool) {
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return nil, time.Time{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDocument+1))
	if err != nil || len(data) == 0 || len(data) > maxDocument {
		return nil, time.Time{}, false
	}
	return data, info.ModTime(), true
}

func usableSampleTime(sampled, now time.Time) bool {
	return !sampled.After(now.Add(futureSkew))
}

type heavyDocument struct {
	sampleTime
	Jobs []heavyJob `json:"jobs"`
}

type heavyJob struct {
	JobKey              string `json:"id"`
	Condition           string `json:"state"`
	Done                bool   `json:"done"`
	StartedUnix         int64  `json:"started_unix"`
	StartedAt           string `json:"started_at"`
	PeakBytes           *int64 `json:"peak_bytes"`
	PeakMemoryBytes     *int64 `json:"peak_memory_bytes"`
	ExpectedPeakBytes   *int64 `json:"expected_peak_bytes"`
	RealizedBytes       *int64 `json:"realized_bytes"`
	RealizedMemoryBytes *int64 `json:"realized_memory_bytes"`
	CurrentMemoryBytes  *int64 `json:"current_memory_bytes"`
	UsedMemoryBytes     *int64 `json:"used_memory_bytes"`
	RampSeconds         int    `json:"ramp_seconds"`
}

func readHeavy(path string, rampSeconds int, now time.Time) (int64, time.Time, bool) {
	var doc heavyDocument
	modTime, ok := readJSON(path, &doc)
	if !ok {
		return 0, time.Time{}, false
	}
	sampled, ok := doc.resolve(modTime)
	if !ok || !usableSampleTime(sampled, now) {
		return 0, time.Time{}, false
	}
	ramp := defaultRamp
	if rampSeconds > 0 {
		ramp = time.Duration(min(rampSeconds, maxRampSeconds)) * time.Second
	}
	seen := map[string]bool{}
	var total int64
	for _, job := range doc.Jobs {
		if key := strings.TrimSpace(job.JobKey); key != "" {
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		total = saturatingAdd(total, job.remaining(now, ramp))
	}
	return total, sampled, true
}

func (j heavyJob) remaining(now time.Time, defaultRamp time.Duration) int64 {
	if j.Done || !activeState(j.Condition) {
		return 0
	}
	peak, ok := firstInt64(j.PeakBytes, j.PeakMemoryBytes, j.ExpectedPeakBytes)
	if !ok || peak <= 0 {
		return 0
	}
	started, ok := j.startedAt()
	if !ok {
		return 0
	}
	if started.After(now.Add(futureSkew)) {
		return 0 // milliseconds or a far-future clock must not pin the full peak indefinitely
	}
	age := now.Sub(started)
	if age < 0 {
		age = 0
	}
	ramp := defaultRamp
	if j.RampSeconds > 0 {
		ramp = time.Duration(min(j.RampSeconds, maxRampSeconds)) * time.Second
	}
	if age >= ramp {
		return 0
	}
	var left int64
	if age == 0 {
		left = peak // avoid converting math.MaxInt64 through float64
	} else {
		left = int64(math.Ceil(float64(peak) * (1 - age.Seconds()/ramp.Seconds())))
	}
	if left <= 0 {
		return 0
	}
	if realized, has := firstInt64(j.RealizedBytes, j.RealizedMemoryBytes, j.CurrentMemoryBytes, j.UsedMemoryBytes); has {
		if realized < 0 || realized >= peak {
			return 0
		}
		// A static realized=0 must not subtract the full peak for the whole freshness window. The time-based ramp
		// remainder bounds every realized value, while a fresh larger realized reading can only reduce it.
		return min(peak-realized, left)
	}
	return min(left, peak)
}

func activeState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "", "starting", "admitted", "active", "running":
		return true
	default:
		return false
	}
}

func (j heavyJob) startedAt() (time.Time, bool) {
	if j.StartedUnix != 0 {
		if j.StartedUnix < 0 {
			return time.Time{}, false
		}
		return time.Unix(j.StartedUnix, 0), true
	}
	if text := strings.TrimSpace(j.StartedAt); text != "" {
		t, err := time.Parse(time.RFC3339Nano, text)
		return t, err == nil
	}
	return time.Time{}, false
}

type hostDocument struct {
	sampleTime
	AvailableBytes       *int64 `json:"available_bytes"`
	AvailableMemoryBytes *int64 `json:"available_memory_bytes"`
	MemAvailableBytes    *int64 `json:"mem_available_bytes"`
}

func readHost(path string, now time.Time) (int64, time.Time, bool) {
	var doc hostDocument
	modTime, ok := readJSON(path, &doc)
	if !ok {
		return 0, time.Time{}, false
	}
	available, ok := firstInt64(doc.AvailableBytes, doc.AvailableMemoryBytes, doc.MemAvailableBytes)
	if !ok || available < 0 {
		return 0, time.Time{}, false
	}
	sampled, ok := doc.resolve(modTime)
	if !ok || !usableSampleTime(sampled, now) {
		return 0, time.Time{}, false
	}
	return available, sampled, true
}

func firstInt64(values ...*int64) (int64, bool) {
	for _, value := range values {
		if value != nil {
			return *value, true
		}
	}
	return 0, false
}

func saturatingAdd(a, b int64) int64 {
	if b <= 0 {
		return max(a, 0)
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}
