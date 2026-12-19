package localimage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/compat"
)

// ArbitraryReadResult is one owner-gated local image read outside a fixed artifact root.
//
// The allowance is off by default and, when enabled by the owner setting, lets the hub admit an
// explicit absolute image path from the manager host. It keeps the same content/size guarantees as
// Read and adds the credential-location and symlink denials the channel image send rules use.
//
//persona:layer library

// SensitivePath reports whether cleanAbs names a credential location that arbitrary-path image
// admission must never read. allowedPrefixes are the pre-existing permitted roots (for example the
// manager scratch directory): a path strictly inside one stays allowed even when it sits under a
// state directory. The check is lexical first; callers additionally resolve existing symlinks and
// check the real path so a link into a credential directory is denied too.
func SensitivePath(cleanAbs, home string, allowedPrefixes ...string) bool {
	p := filepath.Clean(cleanAbs)
	if p == "" || p == "." {
		return true
	}
	folded := foldPath(p)
	for _, root := range allowedPrefixes {
		if root != "" && withinFolded(folded, foldPath(filepath.Clean(root))) {
			return false
		}
	}
	parts := splitFolded(folded)
	base := parts[len(parts)-1]
	// Credential directories by name at any depth. The home may be a symlink alias
	// (/home/<u> -> /data00/home/<u>), so a home-relative prefix alone is not reliable.
	for i, part := range parts {
		if sensitiveDirNames[part] {
			return true
		}
		if part == ".config" && i+1 < len(parts) && (parts[i+1] == "gcloud" || parts[i+1] == "gh") {
			return true
		}
		if part == "keychains" {
			return true
		}
	}
	// Credential directories under the home, matched relative to home like the node path guard.
	if home != "" {
		rel, ok := homeRelativeFolded(folded, foldPath(filepath.Clean(home)))
		if ok {
			relParts := splitFolded(rel)
			for _, dir := range sensitiveHomeDirs {
				d := strings.Split(dir, "/")
				if hasPrefixParts(relParts, d) {
					return true
				}
			}
			for _, f := range sensitiveHomeFiles {
				if rel == f {
					return true
				}
			}
		}
	}
	// The hub/manager state directory itself holds credentials; every entry under it is denied
	// unless an allowed prefix above already exempted it (the assistant scratch tree).
	for i, part := range parts {
		if compat.IsStateDir(part) {
			rest := strings.Join(parts[i+1:], "/")
			if rest == "" {
				return true
			}
			// The assistant scratch root is the one historical allowance; callers pass it as an
			// allowed prefix, so reaching here means no exemption matched.
			return true
		}
	}
	if sensitiveBasename(base) {
		return true
	}
	return false
}

// sensitiveHomeDirs are credential folders under the home, refused whole.
var sensitiveHomeDirs = []string{
	".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker", ".password-store",
	".config/gcloud", ".config/gh", "library/keychains", ".local/share/keyrings",
}

// sensitiveHomeFiles are credential files directly under the home.
var sensitiveHomeFiles = []string{
	".netrc", ".git-credentials", ".npmrc", ".pypirc", ".pgpass",
	".claude/.credentials.json", ".codex/auth.json", ".claude.json",
}

// sensitiveDirNames are credential folder base names refused at any depth (their content is
// credentials by convention).
var sensitiveDirNames = map[string]bool{
	".ssh": true, ".gnupg": true, ".aws": true, ".azure": true, ".kube": true,
	".password-store": true, ".docker": true,
}

// arbitraryKeyNames are private-key file names refused wherever they live.
var arbitraryKeyNames = map[string]bool{
	"id_rsa": true, "id_dsa": true, "id_ecdsa": true, "id_ed25519": true,
	"id_ecdsa_sk": true, "id_ed25519_sk": true,
}

// sensitiveCredentialExts are private key/certificate suffixes.
var sensitiveCredentialExts = []string{
	".key", ".pem", ".crt", ".cer", ".cert", ".p12", ".pfx", ".p8", ".asc", ".gpg", ".kdbx",
}

func sensitiveBasename(base string) bool {
	b := strings.ToLower(base)
	if arbitraryKeyNames[b] {
		return true
	}
	if b == ".env" || strings.HasPrefix(b, ".env.") {
		return true
	}
	for _, ext := range sensitiveCredentialExts {
		if strings.HasSuffix(b, ext) {
			return true
		}
		// Backups beside a credential (key.pem.bak, cert.crt~).
		if strings.Contains(b, ext+".") || strings.HasSuffix(b, ext+"~") {
			return true
		}
	}
	return false
}

// ReadArbitrary reads one image at an explicit absolute path after the owner-gated allowance. It
// refuses relative paths, ".." segments, symlinks (the final entry), directories, empty/oversize
// files, credential locations and non-image bytes. It returns the same stable codes as Read plus
// sensitive_path for a policy denial.
func ReadArbitrary(abs string, home string, allowedPrefixes []string) (string, []byte, string, error) {
	if !filepath.IsAbs(abs) {
		return "", nil, CodeInvalidPath, errors.New("image path must be absolute")
	}
	clean := filepath.Clean(abs)
	if clean != abs {
		return "", nil, CodeInvalidPath, errors.New("image path must be canonical")
	}
	for _, seg := range strings.Split(filepath.ToSlash(clean), "/") {
		if seg == ".." {
			return "", nil, CodeInvalidPath, errors.New("image path must not contain '..'")
		}
	}
	if SensitivePath(clean, home, allowedPrefixes...) {
		return "", nil, CodeSensitivePath, errors.New("image path is in a credential or configuration location")
	}
	// Resolve existing links and check the real target against the same policy. A missing file has
	// no real path; the open/stat below reports not_found.
	if real, err := filepath.EvalSymlinks(clean); err == nil && real != clean {
		if SensitivePath(real, home, allowedPrefixes...) {
			return "", nil, CodeSensitivePath, errors.New("image path resolves to a credential location")
		}
	}
	lst, err := os.Lstat(clean)
	if err != nil {
		return "", nil, localReadCode(err), err
	}
	if lst.Mode()&os.ModeSymlink != 0 {
		return "", nil, CodeInvalidPath, errors.New("symbolic links are not allowed for arbitrary image paths")
	}
	if !lst.Mode().IsRegular() {
		return "", nil, CodeInvalidPath, errors.New("image path is not a regular file")
	}
	if lst.Size() <= 0 {
		return "", nil, CodeInvalidFormat, errors.New("image file is empty")
	}
	if lst.Size() > MaxBytes {
		return "", nil, CodeTooLarge, fmt.Errorf("image exceeds %d MiB limit", MaxBytes>>20)
	}
	f, err := openArbitraryFile(clean)
	if err != nil {
		return "", nil, localReadCode(err), err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", nil, localReadCode(err), err
	}
	if !fi.Mode().IsRegular() {
		return "", nil, CodeInvalidPath, errors.New("image path is not a regular file")
	}
	if fi.Size() <= 0 {
		return "", nil, CodeInvalidFormat, errors.New("image file is empty")
	}
	if fi.Size() > MaxBytes {
		return "", nil, CodeTooLarge, fmt.Errorf("image exceeds %d MiB limit", MaxBytes>>20)
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return "", nil, localReadCode(err), err
	}
	if len(data) == 0 {
		return "", nil, CodeInvalidFormat, errors.New("image file is empty")
	}
	if len(data) > MaxBytes {
		return "", nil, CodeTooLarge, fmt.Errorf("image exceeds %d MiB limit", MaxBytes>>20)
	}
	if _, _, ok := botcard.DetectImageMIME(data); !ok {
		return "", nil, CodeInvalidFormat, errors.New("file bytes are not a supported PNG, JPEG, WebP, GIF or BMP image")
	}
	return filepath.Base(clean), data, "", nil
}

// ReadArbitraryHub is the manager-host entry point for the owner-gated arbitrary-path allowance:
// it resolves the home directory and exempt legacy scratch/artifact roots, then reads the image.
// The returned name is sanitized to a bare file name.
func ReadArbitraryHub(cleanPath, scratchRoot, artifactRoot string) (string, []byte, string, error) {
	home, _ := os.UserHomeDir()
	allowed := []string{strings.TrimSpace(scratchRoot), strings.TrimSpace(artifactRoot)}
	if real, err := filepath.EvalSymlinks(strings.TrimSpace(scratchRoot)); err == nil {
		allowed = append(allowed, real)
	}
	name, data, code, err := ReadArbitrary(cleanPath, home, allowed)
	if err != nil {
		return "", nil, code, err
	}
	return SanitizeName(name), data, "", nil
}

// ReadContainedNamed reads an image strictly inside root and returns a sanitized bare file name.
func ReadContainedNamed(root, relOrAbs string) (string, []byte, string, error) {
	rel, data, code, err := Read(root, relOrAbs)
	if err != nil {
		return "", nil, code, err
	}
	if name := SanitizeName(filepath.Base(rel)); name != "" {
		return name, data, "", nil
	}
	return "evidence.png", data, "", nil
}

// SanitizeName drops control characters and path separators from a file name.
func SanitizeName(raw string) string {
	base := filepath.Base(filepath.FromSlash(raw))
	var b strings.Builder
	for _, r := range base {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

// Stable codes shared with the assistant admission classifier.
const (
	CodeInvalidPath     = "invalid_path"
	CodeInvalidFormat   = "invalid_format"
	CodeTooLarge        = "too_large"
	CodeNotFound        = "not_found"
	CodeLocalUnreadable = "local_unreadable"
	CodeSensitivePath   = "sensitive_path"
)

func foldPath(p string) string {
	if runtime.GOOS == "windows" {
		return strings.ToLower(filepath.ToSlash(p))
	}
	return strings.ToLower(filepath.ToSlash(p))
}

func splitFolded(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
}

func withinFolded(p, root string) bool {
	if root == "" || root == "." || root == "/" {
		return false
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

func homeRelativeFolded(p, home string) (string, bool) {
	if home == "" {
		return "", false
	}
	if rel, ok := strings.CutPrefix(p, home+"/"); ok {
		return rel, true
	}
	return "", false
}

func hasPrefixParts(parts, prefix []string) bool {
	if len(parts) < len(prefix) {
		return false
	}
	for i := range prefix {
		if parts[i] != prefix[i] {
			return false
		}
	}
	return true
}
