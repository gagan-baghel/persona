package memorylab

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

func fixedReplayBundle() ReplayBundle {
	labels := []string{
		LabelUseful, LabelUseful, LabelUseful, LabelUseful,
		LabelUnused, LabelUnused, LabelUnused,
		LabelWrong, LabelWrong,
		LabelContradictory,
		"", "",
	}
	injections := make([]Injection, len(labels))
	for i, label := range labels {
		injections[i] = NewInjection(100, label)
	}
	return NewReplayBundle(injections, []TaskOutcome{
		NewTaskOutcome(true), NewTaskOutcome(true),
		NewTaskOutcome(false), NewTaskOutcome(true),
	})
}

func fixedReplayBundleJSON() replayBundleJSON {
	bundle := fixedReplayBundle()
	wire := replayBundleJSON{
		SchemaVersion: bundle.schemaVersion,
		Injections:    make([]injectionJSON, len(bundle.injections)),
		Tasks:         make([]taskOutcomeJSON, len(bundle.tasks)),
	}
	for i, injection := range bundle.injections {
		wire.Injections[i] = injectionJSON{Bytes: injection.bytes, Label: injection.label}
	}
	for i, task := range bundle.tasks {
		wire.Tasks[i] = taskOutcomeJSON{Successful: task.successful}
	}
	return wire
}

func TestEvaluateFixedSample(t *testing.T) {
	got, err := Evaluate(fixedReplayBundle())
	if err != nil {
		t.Fatal(err)
	}
	if got.totalInjections != 12 || got.labeledInjections != 10 || got.unlabeledInjections != 2 {
		t.Fatalf("coverage counts = total %d, labeled %d, unlabeled %d; want 12, 10, 2",
			got.totalInjections, got.labeledInjections, got.unlabeledInjections)
	}
	if got.useful != 4 || got.unused != 3 || got.wrong != 2 || got.contradictory != 1 {
		t.Fatalf("label counts = useful %d, unused %d, wrong %d, contradictory %d; want 4, 3, 2, 1",
			got.useful, got.unused, got.wrong, got.contradictory)
	}
	if got.labelCoverage != 10.0/12.0 {
		t.Errorf("label_coverage = %v, want %v", got.labelCoverage, 10.0/12.0)
	}
	if got.hitRate != 0.4 {
		t.Errorf("hit_rate = %v, want 0.4", got.hitRate)
	}
	if got.unusedRate != 0.3 {
		t.Errorf("unused_rate = %v, want 0.3", got.unusedRate)
	}
	if got.pollutionRate != 0.3 {
		t.Errorf("pollution_rate = %v, want 0.3", got.pollutionRate)
	}
	if got.totalInjectionBytes != 1200 || got.bytesPerUseful != 300 {
		t.Errorf("bytes = total %d, per useful %v; want 1200, 300", got.totalInjectionBytes, got.bytesPerUseful)
	}
	if got.outcomeTasks != 4 || got.outcomeSuccessful != 3 || got.outcomeProxy != 0.75 {
		t.Errorf("outcome_proxy = %v (%d/%d), want 0.75 (3/4)",
			got.outcomeProxy, got.outcomeSuccessful, got.outcomeTasks)
	}
	if got.outcomeProxy == got.hitRate {
		t.Fatal("outcome_proxy must remain a separate task metric, not a memory hit rate")
	}
}

func TestEvalReportJSONDeterministic(t *testing.T) {
	report, err := Evaluate(fixedReplayBundle())
	if err != nil {
		t.Fatal(err)
	}
	first, err := MarshalEvalReport(report)
	if err != nil {
		t.Fatal(err)
	}
	second, err := MarshalEvalReport(report)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("same report encoded differently:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	want := `{
  "schema_version": 1,
  "total_injections": 12,
  "labeled_injections": 10,
  "unlabeled_injections": 2,
  "useful": 4,
  "unused": 3,
  "wrong": 2,
  "contradictory": 1,
  "total_injection_bytes": 1200,
  "label_coverage": 0.8333333333333334,
  "hit_rate": 0.4,
  "unused_rate": 0.3,
  "pollution_rate": 0.3,
  "bytes_per_useful": 300,
  "outcome_tasks": 4,
  "outcome_successful": 3,
  "outcome_proxy": 0.75
}
`
	if string(first) != want {
		t.Fatalf("report JSON changed:\ngot:\n%s\nwant:\n%s", first, want)
	}
}

type readProbe struct {
	reads int
}

func (r *readProbe) Read([]byte) (int, error) {
	r.reads++
	return 0, errors.New("input must not be read while disabled")
}

func TestRunEvalDisabledBeforeInput(t *testing.T) {
	tests := []struct {
		name   string
		master string
		eval   string
	}{
		{name: "both missing"},
		{name: "master only", master: "1"},
		{name: "eval only", eval: "1"},
		{name: "master not exact", master: "true", eval: "1"},
		{name: "eval not exact", master: "1", eval: "yes"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			getenv := func(key string) string {
				switch key {
				case EnvMemoryLab:
					return test.master
				case EnvMemoryLabEval:
					return test.eval
				default:
					return ""
				}
			}
			input := &readProbe{}
			var stdout, stderr bytes.Buffer
			if code := RunEval(input, &stdout, &stderr, getenv); code != 0 {
				t.Fatalf("exit = %d, want 0; stderr = %q", code, stderr.String())
			}
			if stdout.String() != "disabled\n" {
				t.Errorf("stdout = %q, want disabled newline", stdout.String())
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
			if input.reads != 0 {
				t.Errorf("input reads = %d, want zero", input.reads)
			}
		})
	}
}

func TestRunEvalEnabledIsDeterministic(t *testing.T) {
	input, err := json.Marshal(fixedReplayBundleJSON())
	if err != nil {
		t.Fatal(err)
	}
	getenv := func(key string) string {
		if key == EnvMemoryLab || key == EnvMemoryLabEval {
			return "1"
		}
		return ""
	}
	run := func() []byte {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := RunEval(bytes.NewReader(input), &stdout, &stderr, getenv); code != 0 {
			t.Fatalf("exit = %d, want 0; stderr = %q", code, stderr.String())
		}
		if stderr.Len() != 0 {
			t.Fatalf("stderr = %q, want empty", stderr.String())
		}
		return stdout.Bytes()
	}
	first, second := run(), run()
	if !bytes.Equal(first, second) {
		t.Fatalf("same replay produced different output:\nfirst:\n%s\nsecond:\n%s", first, second)
	}
	report, err := Evaluate(fixedReplayBundle())
	if err != nil {
		t.Fatal(err)
	}
	want, err := MarshalEvalReport(report)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, want) {
		t.Fatalf("CLI report =\n%s\nwant:\n%s", first, want)
	}
}

func TestEvaluateZeroDenominators(t *testing.T) {
	report, err := Evaluate(NewReplayBundle([]Injection{
		NewInjection(50, LabelUnused),
		NewInjection(50, ""),
	}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if report.bytesPerUseful != 0 || report.hitRate != 0 || report.outcomeProxy != 0 {
		t.Fatalf("zero-denominator metrics = bytes %v, hit %v, outcome %v; want zero",
			report.bytesPerUseful, report.hitRate, report.outcomeProxy)
	}
	for name, value := range map[string]float64{
		"label_coverage":   report.labelCoverage,
		"hit_rate":         report.hitRate,
		"unused_rate":      report.unusedRate,
		"pollution_rate":   report.pollutionRate,
		"bytes_per_useful": report.bytesPerUseful,
		"outcome_proxy":    report.outcomeProxy,
	} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			t.Errorf("%s = %v, want a finite number", name, value)
		}
	}
}

func TestEvaluateRejectsInvalidReplay(t *testing.T) {
	tests := []struct {
		name   string
		bundle ReplayBundle
		want   string
	}{
		{
			name:   "schema version",
			bundle: ReplayBundle{},
			want:   "unsupported schema_version",
		},
		{
			name: "negative bytes",
			bundle: ReplayBundle{schemaVersion: ReplaySchemaVersion, injections: []Injection{
				NewInjection(-1, LabelUseful),
			}},
			want: "negative bytes",
		},
		{
			name: "unknown label",
			bundle: ReplayBundle{schemaVersion: ReplaySchemaVersion, injections: []Injection{
				NewInjection(1, "unreviewed"),
			}},
			want: "unknown label",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Evaluate(test.bundle)
			if err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("error = %v, want text %q", err, test.want)
			}
		})
	}
}
