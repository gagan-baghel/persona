package memorylab

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// ProjectEvalReport exposes the stable wire DTO without memory text or task identifiers.
func ProjectEvalReport(report EvalReport) assistantwire.MemoryQualityReport {
	return assistantwire.MemoryQualityReport{
		SchemaVersion:       report.schemaVersion,
		TotalInjections:     report.totalInjections,
		LabeledInjections:   report.labeledInjections,
		UnlabeledInjections: report.unlabeledInjections,
		Useful:              report.useful,
		Unused:              report.unused,
		Wrong:               report.wrong,
		Contradictory:       report.contradictory,
		TotalInjectionBytes: report.totalInjectionBytes,
		LabelCoverage:       report.labelCoverage,
		HitRate:             report.hitRate,
		UnusedRate:          report.unusedRate,
		PollutionRate:       report.pollutionRate,
		BytesPerUseful:      report.bytesPerUseful,
		OutcomeTasks:        report.outcomeTasks,
		OutcomeSuccessful:   report.outcomeSuccessful,
		OutcomeProxy:        report.outcomeProxy,
	}
}

// MarshalEvalReport returns stable, indented JSON followed by one newline.
// Struct field order, rather than map iteration, determines the byte stream.
func MarshalEvalReport(report EvalReport) ([]byte, error) {
	wire := ProjectEvalReport(report)
	encoded, err := json.MarshalIndent(wire, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("memorylab: encode report: %w", err)
	}
	return append(encoded, '\n'), nil
}

// RunEval executes the local replay CLI. The gates are checked before any
// input read. It uses no network, privileged API, or model client.
func RunEval(stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	if !ConfigFromEnv(getenv).EvalEnabled() {
		_, _ = fmt.Fprintln(stdout, "disabled")
		return 0
	}

	bundle, err := decodeReplayBundle(stdin)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "persona-memory-eval: %v\n", err)
		return 1
	}
	report, err := Evaluate(bundle)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "persona-memory-eval: %v\n", err)
		return 1
	}
	encoded, err := MarshalEvalReport(report)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "persona-memory-eval: %v\n", err)
		return 1
	}
	if _, err := stdout.Write(encoded); err != nil {
		_, _ = fmt.Fprintf(stderr, "persona-memory-eval: write report: %v\n", err)
		return 1
	}
	return 0
}

func decodeReplayBundle(input io.Reader) (ReplayBundle, error) {
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	var wire replayBundleJSON
	if err := decoder.Decode(&wire); err != nil {
		return ReplayBundle{}, fmt.Errorf("decode replay bundle: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return ReplayBundle{}, errors.New("decode replay bundle: expected one JSON value")
	}
	return wire.bundle(), nil
}
