// Visualization fragment guards enforce fail-closed path, symlink, extension and size
// checks when reading inline visualization fragments (Codex, Claude Code, and Antigravity
// sessions). They are part of the secgate security-gate domain.
package secgate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// MaxBytes is the hard cap for one visualization fragment (1 MiB).
const MaxBytes = 1 << 20

// HasAllowedExt reports whether path has an allowed visualization extension (.html, .htm, .svg).
func HasAllowedExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm", ".svg":
		return true
	default:
		return false
	}
}

// ReadCodex reads a Codex visualization fragment under <home>/visualizations/<YYYY>/<MM>/<DD>/<ownerOrMain>/<file>.
func ReadCodex(home, ownerID, mainThreadID, rawPath string, validID func(string) bool) (string, error) {
	base, err := filepath.EvalSymlinks(filepath.Join(home, "visualizations"))
	if err != nil {
		return "", err
	}
	clean, err := filepath.EvalSymlinks(filepath.Clean(rawPath))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, clean)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("visualization path outside %s: %s", base, rawPath)
	}
	// visualizations/<YYYY>/<MM>/<DD>/<codex session id>/<file>
	parts := strings.Split(rel, string(os.PathSeparator))
	if len(parts) != 5 || parts[4] == "" || (validID != nil && !validID(parts[3])) {
		return "", fmt.Errorf("unexpected visualization layout: %s", rel)
	}
	if parts[3] != ownerID && (mainThreadID == "" || parts[3] != mainThreadID) {
		return "", fmt.Errorf("visualization session %s does not own %s", ownerID, parts[3])
	}
	return readRegularBounded(clean)
}

// ReadScopedFile reads a visualization fragment strictly contained inside allowedRoot after resolving symlinks.
// Only regular .html, .htm, or .svg files up to MaxBytes are permitted.
func ReadScopedFile(allowedRoot, rawPath string) (string, error) {
	if strings.TrimSpace(allowedRoot) == "" || strings.TrimSpace(rawPath) == "" {
		return "", fmt.Errorf("empty visualization root or path")
	}
	if !HasAllowedExt(rawPath) {
		return "", fmt.Errorf("unsupported visualization extension: %s", rawPath)
	}
	base, err := filepath.EvalSymlinks(filepath.Clean(allowedRoot))
	if err != nil {
		return "", err
	}
	clean, err := filepath.EvalSymlinks(filepath.Clean(rawPath))
	if err != nil {
		return "", err
	}
	if !HasAllowedExt(clean) {
		return "", fmt.Errorf("unsupported visualization extension: %s", clean)
	}
	rel, err := filepath.Rel(base, clean)
	if err != nil || rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("visualization path outside %s: %s", base, rawPath)
	}
	return readRegularBounded(clean)
}

// ReadClaude reads a visualization fragment owned by a Claude Code session under
// <filepath.Dir(transcriptPath)>/<sessionID>/visualizations/.
func ReadClaude(transcriptPath, sessionID, rawPath string) (string, error) {
	if strings.TrimSpace(transcriptPath) == "" || strings.TrimSpace(sessionID) == "" ||
		strings.ContainsAny(sessionID, `/\`) || sessionID == "." || sessionID == ".." {
		return "", fmt.Errorf("invalid Claude visualization scope for session %q", sessionID)
	}
	root := filepath.Join(filepath.Dir(transcriptPath), sessionID, "visualizations")
	return ReadScopedFile(root, rawPath)
}

// ReadAgyBrain reads a visualization fragment owned by an Antigravity conversation under
// <agyRoot>/brain/<conversation>/.
func ReadAgyBrain(agyRoot, conversation, rawPath string) (string, error) {
	if strings.TrimSpace(agyRoot) == "" || strings.TrimSpace(conversation) == "" ||
		strings.ContainsAny(conversation, `/\`) || conversation == "." || conversation == ".." {
		return "", fmt.Errorf("invalid Antigravity visualization scope for conversation %q", conversation)
	}
	root := filepath.Join(agyRoot, "brain", conversation)
	return ReadScopedFile(root, rawPath)
}

func readRegularBounded(clean string) (string, error) {
	st, err := os.Stat(clean)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Size() > MaxBytes {
		return "", fmt.Errorf("visualization %s is not a readable fragment under %d bytes", clean, MaxBytes)
	}
	data, err := os.ReadFile(clean)
	if err != nil {
		return "", err
	}
	if len(data) > MaxBytes {
		return "", fmt.Errorf("visualization %s exceeds %d bytes", clean, MaxBytes)
	}
	return string(data), nil
}
