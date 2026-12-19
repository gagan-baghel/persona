package update

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

// Separated mutable byte slices prevent the Go compiler from constant-folding "dist/README.md"
// or "dist/index.json" into internal/update's own binary data (which personad and persona-node link).
var (
	runtimepkgDistDir    = []byte("dist")
	runtimepkgReadmeName = []byte("README.md")
	runtimepkgIndexName  = []byte("index.json")
	runtimepkgPartSuffix = []byte(".tar.gz")
)

// CheckRuntimePackages refuses a personad or persona-node Go executable whose embedded internal/runtimepkg/dist
// is empty (built without go generate ./internal/runtimepkg). It reads the executable without running it, so it
// works across OS and architecture targets (for example a Windows node package published on a Linux hub).
//
// Non-Go files, non-node programs (persona-manager, persona-link), and synthetic test stubs that do not embed
// internal/runtimepkg/dist pass without error, matching CheckEdition and CheckReplace.
func CheckRuntimePackages(path, what string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return CheckRuntimePackagesFile(f, what)
}

// CheckRuntimePackagesFile is CheckRuntimePackages on an already-open regular file (for os.Root containment).
func CheckRuntimePackagesFile(f *os.File, what string) error {
	st, err := f.Stat()
	if err != nil {
		return err
	}
	applicable, ok, err := inspectRuntimePackages(f, st.Size())
	if err != nil {
		return err
	}
	if applicable && !ok {
		return fmt.Errorf("%s carries no embedded runtime packages (built without go generate ./internal/runtimepkg)", what)
	}
	return nil
}

func inspectRuntimePackagesPath(path string) (applicable, ok bool) {
	f, err := os.Open(path)
	if err != nil {
		return false, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return false, false
	}
	applicable, ok, err = inspectRuntimePackages(f, st.Size())
	if err != nil {
		return false, false
	}
	return applicable, ok
}

// inspectRuntimePackages checks whether f is a Go node executable carrying internal/runtimepkg/dist (applicable)
// and whether its embedded dist includes index.json and at least one packed <dir>-<16 hex>.tar.gz part (ok).
func inspectRuntimePackages(f io.ReaderAt, size int64) (applicable, ok bool, err error) {
	info, err := buildinfo.Read(f)
	if err != nil {
		return false, false, nil // not a readable Go executable
	}
	isNodeProgram := strings.HasSuffix(info.Path, "/cmd/"+nodeproto.ProgramPersonad) ||
		strings.HasSuffix(info.Path, "/cmd/"+nodeproto.ProgramPersonaNode)
	if !isNodeProgram {
		return false, false, nil
	}
	isPersonaModule := info.Path == "github.com/nwverse/persona/server/cmd/"+nodeproto.ProgramPersonad ||
		info.Path == "github.com/nwverse/persona/server/cmd/"+nodeproto.ProgramPersonaNode
	hasReadme, hasIndex, hasPart, err := scanEmbeddedRuntimePackages(io.NewSectionReader(f, 0, size))
	if err != nil {
		return false, false, err
	}
	if !hasReadme && !isPersonaModule {
		return false, false, nil
	}
	return true, hasIndex && hasPart, nil
}

func scanEmbeddedRuntimePackages(r io.Reader) (hasReadme, hasIndex, hasPart bool, err error) {
	const (
		chunkSize = 1 << 20
		overlap   = 256
	)
	prefix := make([]byte, len(runtimepkgDistDir)+1)
	copy(prefix, runtimepkgDistDir)
	prefix[len(runtimepkgDistDir)] = '/'

	buf := make([]byte, overlap+chunkSize)
	kept := 0
	for {
		n, readErr := r.Read(buf[kept:])
		if n > 0 {
			window := buf[:kept+n]
			rest := window
			for {
				idx := bytes.Index(rest, prefix)
				if idx < 0 {
					break
				}
				after := rest[idx+len(prefix):]
				if !hasReadme && bytes.HasPrefix(after, runtimepkgReadmeName) {
					hasReadme = true
				}
				if !hasIndex && bytes.HasPrefix(after, runtimepkgIndexName) {
					hasIndex = true
				}
				if !hasPart && hasRuntimePartName(after) {
					hasPart = true
				}
				if hasIndex && hasPart {
					return hasReadme, true, true, nil
				}
				rest = after
			}
			kept = min(overlap, len(window))
			copy(buf, window[len(window)-kept:])
		}
		if errors.Is(readErr, io.EOF) {
			return hasReadme, hasIndex, hasPart, nil
		}
		if readErr != nil {
			return false, false, false, readErr
		}
	}
}

// hasRuntimePartName reports whether b starts with a runtimepkg part file name: <dir>-<16 lowercase hex>.tar.gz.
func hasRuntimePartName(b []byte) bool {
	limit := min(len(b), 96)
	i := bytes.Index(b[:limit], runtimepkgPartSuffix)
	if i < 18 {
		return false
	}
	hexStart := i - 16
	if b[hexStart-1] != '-' {
		return false
	}
	for _, c := range b[hexStart:i] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	dir := b[:hexStart-1]
	if len(dir) == 0 || len(dir) > 64 {
		return false
	}
	for idx, c := range dir {
		valid := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || (idx > 0 && (c == '-' || c == '_' || c == '.'))
		if !valid {
			return false
		}
	}
	return true
}
