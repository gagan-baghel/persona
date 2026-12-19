// Package visualevidence holds the admission policy for structured screenshots attached to
// task decisions: stable failure classes, caller-fixable pre-commit refusals, and the narrow
// ask_user-to-task_review routing rule. It performs no filesystem, node RPC, database or upload
// work and keeps the assistant root package small.
//
//persona:layer library
package visualevidence

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/botcard"
)

const (
	CodeInvalidPath       = "invalid_path"
	CodeInvalidFormat     = "invalid_format"
	CodeTooLarge          = "too_large"
	CodeNotFound          = "not_found"
	CodeLocalUnreadable   = "local_unreadable"
	CodeRemoteUnavailable = "remote_unavailable"
	CodeTodoImage         = "todo_image_unavailable"
	// codeSensitivePath matches localimage.CodeSensitivePath without adding an exported record
	// to this ratcheted component.
	codeSensitivePath = "sensitive_path"
)

// deterministicCodes are failures the caller can fix by changing the path, file or image
// reference. remote_unavailable, timeout and upload_failed are environmental and stay
// fail-open. read_failed is retained for asks persisted by older managers.
var deterministicCodes = map[string]bool{
	CodeInvalidPath:     true,
	CodeInvalidFormat:   true,
	CodeTooLarge:        true,
	CodeNotFound:        true,
	CodeLocalUnreadable: true,
	CodeTodoImage:       true,
	codeSensitivePath:   true,
	"read_failed":       true,
}

// Deterministic reports whether code names a caller-fixable evidence error rather than a
// transient node, read-stream or Feishu outage.
func Deterministic(code string) bool { return deterministicCodes[strings.TrimSpace(code)] }

// DisplayReadCode preserves the legacy card marker for local file failures.
func DisplayReadCode(code string) string {
	switch code {
	case CodeNotFound, CodeLocalUnreadable:
		return "read_failed"
	default:
		return code
	}
}

// AdmissionShot is the normalized fields needed for one screenshot. previewURL is accepted
// only after the caller's normal URL validation.
type AdmissionShot func(i int) (label, imgKey, path, previewURL string)

// AdmissionReader performs the same bounded containment/read used by card preparation. It
// returns a stable code and a non-nil error when the screenshot cannot be read.
type AdmissionReader func(ctx context.Context, i int) (code string, err error)

// FixEnglish tells the caller how to repair a deterministic admission failure. It never
// includes the raw path, machine id or operating-system error.
func FixEnglish(code string) string {
	switch code {
	case CodeInvalidPath, "read_failed":
		return "use a path strictly inside the task agent's bound working directory, the configured hub artifact root, or the manager scratch directory; symlinks cannot escape an allowed root"
	case CodeNotFound:
		return "create the file at that location, or pass a valid img_key or preview_url"
	case CodeLocalUnreadable:
		return "make the file readable on that computer, or pass a valid img_key or preview_url"
	case CodeInvalidFormat:
		return "convert it to a supported PNG, JPEG, WebP, GIF or BMP image, or pass a valid img_key or preview_url"
	case CodeTooLarge:
		return "resize or compress it to at most 5 MiB, or pass a valid img_key or preview_url"
	case codeSensitivePath:
		return "choose an image outside credential, key, certificate and hub data locations (for example a workspace or scratch folder), or pass a valid img_key or preview_url"
	case CodeTodoImage:
		return "attach the image to this task first, or pass a valid img_key, path or preview_url"
	default:
		return "pass a valid img_key or preview_url, or use a supported image inside an allowed location"
	}
}

// PreflightError turns deterministic refusals into the root tool error. The review was not
// committed and no previous decision was superseded.
func PreflightError(refused []string) error {
	if len(refused) == 0 {
		return nil
	}
	return fmt.Errorf("visual_evidence rejected before the review was committed; no review, state change, superseded decision or new card was saved:\n%s\nCorrect the call and retry task_review", strings.Join(refused, "\n"))
}

// PreflightNotice summarizes preview-backed deterministic failures without blocking the decision.
func PreflightNotice(warnings []string) string {
	if len(warnings) == 0 {
		return ""
	}
	return "\n\nVisual evidence preflight warning (the decision still proceeds because each item has a usable preview_url): " + strings.Join(warnings, "; ")
}

// Preflight reads unresolved local screenshots before a needs_user review is committed.
// A deterministic failure blocks only when that item would otherwise have no usable image or
// preview. A valid img_key makes its path irrelevant; a valid preview keeps the decision
// deliverable and produces a non-blocking warning. Transient failures are ignored here and
// retain the existing fail-open delivery policy. Returned sentences contain indexes, labels,
// stable reason codes and fix guidance, never raw paths or machine ids.
func Preflight(ctx context.Context, count int, shot AdmissionShot, read AdmissionReader,
	perImageTimeout, totalTimeout time.Duration) (refused, warnings []string) {
	if count == 0 || shot == nil || read == nil {
		return nil, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, totalTimeout)
	defer cancel()
	limit := min(count, MaxScreenshots)
	for i := 0; i < limit; i++ {
		label, imgKey, p, preview := shot(i)
		if botcard.ValidImageKey(strings.TrimSpace(imgKey)) || strings.TrimSpace(p) == "" {
			continue
		}
		if probeCtx.Err() != nil {
			return refused, warnings // total budget exhausted: environmental, fail open
		}
		imgCtx, imgCancel := context.WithTimeout(probeCtx, perImageTimeout)
		code, err := read(imgCtx, i)
		imgCancel()
		if err == nil || !Deterministic(code) {
			continue
		}
		label = strings.TrimSpace(label)
		if label == "" {
			label = fmt.Sprintf("screenshot %d", i+1)
		}
		line := fmt.Sprintf("visual_evidence.screenshots[%d] %q: %s. Fix: %s", i, label, code, FixEnglish(code))
		if _, ok := botcard.NormalizeVisualURL(strings.TrimSpace(preview)); ok {
			warnings = append(warnings, line+" The preview_url remains available, so the decision can proceed.")
			continue
		}
		refused = append(refused, line)
	}
	return refused, warnings
}
