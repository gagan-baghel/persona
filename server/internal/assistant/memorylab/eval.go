package memorylab

import (
	"fmt"
	"math"
)

// Evaluate computes memory quality metrics without reading external state.
// Unlabeled injections count only toward label coverage and total bytes.
func Evaluate(bundle ReplayBundle) (EvalReport, error) {
	if bundle.schemaVersion != ReplaySchemaVersion {
		return EvalReport{}, fmt.Errorf("memorylab: unsupported schema_version %d", bundle.schemaVersion)
	}

	report := EvalReport{
		schemaVersion:   ReplaySchemaVersion,
		totalInjections: len(bundle.injections),
		outcomeTasks:    len(bundle.tasks),
	}
	for i, injection := range bundle.injections {
		if injection.bytes < 0 {
			return EvalReport{}, fmt.Errorf("memorylab: injection %d has negative bytes", i)
		}
		if injection.bytes > math.MaxInt64-report.totalInjectionBytes {
			return EvalReport{}, fmt.Errorf("memorylab: injection bytes overflow at index %d", i)
		}
		report.totalInjectionBytes += injection.bytes

		switch injection.label {
		case "":
			report.unlabeledInjections++
		case LabelUseful:
			report.useful++
		case LabelUnused:
			report.unused++
		case LabelWrong:
			report.wrong++
		case LabelContradictory:
			report.contradictory++
		default:
			return EvalReport{}, fmt.Errorf("memorylab: injection %d has unknown label %q", i, injection.label)
		}
	}
	for _, task := range bundle.tasks {
		if task.successful {
			report.outcomeSuccessful++
		}
	}

	report.labeledInjections = report.totalInjections - report.unlabeledInjections
	report.labelCoverage = ratio(report.labeledInjections, report.totalInjections)
	report.hitRate = ratio(report.useful, report.labeledInjections)
	report.unusedRate = ratio(report.unused, report.labeledInjections)
	report.pollutionRate = ratio(report.wrong+report.contradictory, report.labeledInjections)
	if report.useful > 0 {
		report.bytesPerUseful = float64(report.totalInjectionBytes) / float64(report.useful)
	}
	report.outcomeProxy = ratio(report.outcomeSuccessful, report.outcomeTasks)
	return report, nil
}

func ratio(numerator, denominator int) float64 {
	if denominator == 0 {
		return 0
	}
	return float64(numerator) / float64(denominator)
}
