package managedworkspace

import "strings"

const (
	GitStderrTail                  = 8 << 10
	workspaceGitStderrSummaryLimit = 384
	// workspaceGitTimeoutSummary is the receipt label for a Git command cut by the executor timeout.
	// It is a fixed, path-free phrase so a timeout is never collapsed into "unrecognized git diagnostic".
	workspaceGitTimeoutSummary = "git command timed out"
)

// GitFailureSummary builds the bounded receipt summary for a failed Git command. A context
// deadline (the executor's command timeout) is reported with an explicit label first; the captured
// stderr is still scanned for recognized local worktree/checkout phrases.
func GitFailureSummary(stderr string, timedOut bool) string {
	summary := workspaceGitStderrSummary(stderr)
	if !timedOut {
		return summary
	}
	if summary == "" || summary == "unrecognized git diagnostic" {
		return workspaceGitTimeoutSummary
	}
	if len(workspaceGitTimeoutSummary)+len(", ")+len(summary) > workspaceGitStderrSummaryLimit {
		return workspaceGitTimeoutSummary
	}
	return workspaceGitTimeoutSummary + ", " + summary
}

// Use fixed labels for object failures even when Git puts a path or object ID
// between the words of the diagnostic.
func MissingObjectDiagnostic(text string) string {
	for _, phrase := range [...]string{
		"promisor remote",
		"promisor object",
		"partial clone",
		"partial-clone",
		"lazy fetching disabled",
		"lazy fetch disabled",
		"lazy fetch is disabled",
		"lazy fetching is disabled",
		"git_no_lazy_fetch",
		"missing blob",
		"missing tree",
		"missing commit",
		"missing object",
		"bad object",
		"bad tree object",
		"invalid object",
		"missing promisor",
		"unable to read blob",
		"unable to read tree",
		"unable to read sha1 file",
		"could not read object",
		"could not fetch object",
		"unable to read object",
		"failed to read object",
		"lazy-fetch",
		"lazy fetch",
	} {
		if strings.Contains(text, phrase) {
			return phrase
		}
	}
	return ""
}

// Git, remotes and credential helpers can write arbitrary text to stderr.
// Persist only recognized diagnostic phrases so URLs, headers, and unlabeled
// secrets cannot flow from the subprocess into the receipt.
func workspaceGitStderrSummary(stderr string) string {
	normalized := strings.ToLower(strings.Join(strings.Fields(stderr), " "))
	if normalized == "" {
		return ""
	}
	var summary strings.Builder
	summary.WriteString(MissingObjectDiagnostic(normalized))
	// Protocol names can be arbitrary remote helpers. Never copy them into the receipt.
	if strings.Contains(normalized, "transport '") && strings.Contains(normalized, "' not allowed") {
		if summary.Len() != 0 {
			summary.WriteString(", ")
		}
		summary.WriteString("transport not allowed")
	}
	for _, phrase := range [...]string{
		"protocol not allowed",
		"authentication failed",
		"could not read username",
		"terminal prompts disabled",
		"permission denied",
		"repository not found",
		"could not resolve host",
		"failed to connect",
		"connection refused",
		"connection reset",
		"connection timed out",
		"operation timed out",
		"certificate verification failed",
		"ssl certificate problem",
		"the requested url returned error",
		"couldn't find remote ref",
		"not our ref",
		"unadvertised object",
		"early eof",
		"remote end hung up unexpectedly",
		"no space left on device",
		"disk quota exceeded",
		// Local worktree/checkout diagnostics (#26906). These phrases are path-free on purpose:
		// Git may append the offending path after the phrase, but the matched token itself carries
		// no user path or credential, and the summary is whitespace-normalized and length-bounded.
		"already exists",
		"already checked out",
		"already used by worktree",
		"missing but already registered worktree",
		"invalid reference",
		"not a valid object name",
		"cannot lock ref",
		"unable to create file",
		"index.lock",
		"context deadline exceeded",
	} {
		if !strings.Contains(normalized, phrase) {
			continue
		}
		if summary.Len()+len(", ")+len(phrase) > workspaceGitStderrSummaryLimit {
			break
		}
		if summary.Len() != 0 {
			summary.WriteString(", ")
		}
		summary.WriteString(phrase)
	}
	if summary.Len() == 0 {
		return "unrecognized git diagnostic"
	}
	return summary.String()
}
