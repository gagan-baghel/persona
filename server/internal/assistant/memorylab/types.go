package memorylab

import "slices"

// ReplaySchemaVersion is the only replay input and report schema this package emits.
const ReplaySchemaVersion = 1

// Effect labels are untyped constants to keep this library free of named primitives.
// An omitted or empty label means unlabeled, never unused.
const (
	LabelUseful        = "useful"
	LabelUnused        = "unused"
	LabelWrong         = "wrong"
	LabelContradictory = "contradictory"
)

// ReplayBundle is a local, privacy-preserving evaluation input. Bytes are
// captured at injection time so replay needs no memory text or online state.
type ReplayBundle struct {
	schemaVersion int
	injections    []Injection
	tasks         []TaskOutcome
}

// NewReplayBundle constructs an input at the current schema version.
func NewReplayBundle(injections []Injection, tasks []TaskOutcome) ReplayBundle {
	return ReplayBundle{
		schemaVersion: ReplaySchemaVersion,
		injections:    slices.Clone(injections),
		tasks:         slices.Clone(tasks),
	}
}

// SchemaVersion returns the replay input format version.
func (b ReplayBundle) SchemaVersion() int { return b.schemaVersion }

// Injections returns an independent copy of the injected entries.
func (b ReplayBundle) Injections() []Injection { return slices.Clone(b.injections) }

// Tasks returns an independent copy of the task outcomes.
func (b ReplayBundle) Tasks() []TaskOutcome { return slices.Clone(b.tasks) }

// Injection is one memory entry included in a prompt.
type Injection struct {
	bytes int64
	label string
}

// NewInjection constructs one injected entry. Evaluate validates bytes and label.
func NewInjection(bytes int64, label string) Injection {
	return Injection{bytes: bytes, label: label}
}

// Bytes returns the prompt bytes occupied by this entry.
func (i Injection) Bytes() int64 { return i.bytes }

// Label returns the effect label, or an empty string when unlabeled.
func (i Injection) Label() string { return i.label }

// TaskOutcome records task acceptance independently of memory usefulness.
type TaskOutcome struct {
	successful bool
}

// NewTaskOutcome constructs one independently assessed task result.
func NewTaskOutcome(successful bool) TaskOutcome { return TaskOutcome{successful: successful} }

// Successful reports whether the task passed its own acceptance check.
func (o TaskOutcome) Successful() bool { return o.successful }

// EvalReport contains counts and rates with explicit denominators. Rates with
// a zero denominator are zero. BytesPerUseful is zero when Useful is zero.
// MarshalEvalReport exposes the report as its stable JSON DTO.
type EvalReport struct {
	schemaVersion       int
	totalInjections     int
	labeledInjections   int
	unlabeledInjections int
	useful              int
	unused              int
	wrong               int
	contradictory       int
	totalInjectionBytes int64
	labelCoverage       float64
	hitRate             float64
	unusedRate          float64
	pollutionRate       float64
	bytesPerUseful      float64
	outcomeTasks        int
	outcomeSuccessful   int
	outcomeProxy        float64
}

// The private wire shapes keep JSON fields independent from the library values.
type replayBundleJSON struct {
	SchemaVersion int               `json:"schema_version"`
	Injections    []injectionJSON   `json:"injections"`
	Tasks         []taskOutcomeJSON `json:"tasks,omitempty"`
}

type injectionJSON struct {
	Bytes int64  `json:"bytes"`
	Label string `json:"label,omitempty"`
}

type taskOutcomeJSON struct {
	Successful bool `json:"successful"`
}

func (w replayBundleJSON) bundle() ReplayBundle {
	bundle := ReplayBundle{
		schemaVersion: w.SchemaVersion,
		injections:    make([]Injection, len(w.Injections)),
		tasks:         make([]TaskOutcome, len(w.Tasks)),
	}
	for i, injection := range w.Injections {
		bundle.injections[i] = NewInjection(injection.Bytes, injection.Label)
	}
	for i, task := range w.Tasks {
		bundle.tasks[i] = NewTaskOutcome(task.Successful)
	}
	return bundle
}
