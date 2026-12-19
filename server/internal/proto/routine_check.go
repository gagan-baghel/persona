package proto

import (
	"errors"
	"fmt"
	"regexp"
)

const MethodRoutineCheck = "routine.check"

// MethodWatchCheck is separate so an older node cannot return a partial observation.
const MethodWatchCheck = "watch.check"

const WatchCheckMaxTimeout = 120
const WatchCheckSummaryBytes = 2048
const WatchCheckConcurrency = 8
const WatchCheckRegexOutputBytes = 1 << 20
const WatchCheckMatchAnyMax = 32

const (
	RoutineCheckDefaultTimeout = 30
	RoutineCheckMaxTimeout     = 60
	RoutineCheckMaxCommand     = 4096
)

type RoutineCheckParams struct {
	Command    string   `json:"command"`
	Timeout    int      `json:"timeout_s"`
	Match      string   `json:"match,omitempty"`
	MatchAny   []string `json:"match_any,omitempty"`
	MatchRegex string   `json:"match_regex,omitempty"`
}

// ValidateWatchPatterns validates the optional matching modes before executing a command.
func ValidateWatchPatterns(match string, matchAny []string, matchRegex string) (*regexp.Regexp, error) {
	if len(match) > 2048 || len(matchAny) > WatchCheckMatchAnyMax || len(matchRegex) > 2048 {
		return nil, errors.New("watch patterns exceed the size limit")
	}
	if (match != "" && (len(matchAny) != 0 || matchRegex != "")) || (len(matchAny) != 0 && matchRegex != "") {
		return nil, errors.New("choose only one of match, match_any or match_regex")
	}
	for _, literal := range matchAny {
		if literal == "" || len(literal) > 2048 {
			return nil, errors.New("watch match_any entries must be nonempty literals of at most 2048 bytes")
		}
	}
	if matchRegex == "" {
		return nil, nil
	}
	re, err := regexp.Compile(matchRegex)
	if err != nil {
		return nil, fmt.Errorf("invalid watch match_regex %q: %w", matchRegex, err)
	}
	return re, nil
}

type RoutineCheckResult struct {
	ExitCode   int    `json:"exit_code"`
	Reason     string `json:"reason,omitempty"`
	OutputHash string `json:"output_hash,omitempty"`
	Summary    string `json:"summary,omitempty"`
	Matched    bool   `json:"matched,omitempty"`
}
