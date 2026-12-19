package voice

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// officialPackageSources are the files the official voice package ports from persona, as paths under server/internal:
// the module's production Go files and its manifest (not tests, test helpers such as voicetest and testdata, nor this
// record's own files), the voice prompts and tool descriptions, the shared MCP language line and the voice locale
// catalogs. The same rule as scripts/ci/voice_package_record.py's covered(). The minimal copies the port makes of other
// packages' declarations (channel, transcript, proto, nodeproto, compat) are not covered: they change for other reasons.
func officialPackageSources(t *testing.T) []string {
	t.Helper()
	var out []string
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		switch {
		case e.IsDir(), strings.HasSuffix(name, "_test.go"), strings.HasPrefix(name, "official_package."):
		case strings.HasSuffix(name, ".go"), name == "module.json":
			out = append(out, path.Join("modules/voice", name))
		}
	}
	internal := filepath.Join("..", "..")
	for _, dir := range []string{"prompts/voice", "prompts/mcp/voice"} {
		err := filepath.WalkDir(filepath.Join(internal, filepath.FromSlash(dir)), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(internal, p)
			out = append(out, filepath.ToSlash(rel))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	out = append(out, "prompts/shared/mcp_language.md")
	locales, err := filepath.Glob(filepath.Join(internal, "i18n", "locales", "*", "voice-*.json"))
	if err != nil || len(locales) == 0 {
		t.Fatalf("voice locales: %v %v", locales, err)
	}
	for _, p := range locales {
		rel, err := filepath.Rel(internal, p)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(rel))
	}
	slices.Sort(out)
	return out
}

// officialPackageDigest is the digest official_package.json records: sha256 over each source's path and the sha256
// of its bytes, in path order.
func officialPackageDigest(t *testing.T) string {
	t.Helper()
	h := sha256.New()
	for _, rel := range officialPackageSources(t) {
		b, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		h.Write([]byte(rel + "\x00" + hex.EncodeToString(sum[:]) + "\n"))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// TestOfficialPackageRecordsThisCode: the record names a version and the digest of the code as it is. A change to the
// ported code fails here until the record carries the new digest and a higher version (the merge gate,
// scripts/ci/voice_package_record.py, checks the same on the merge and refuses a new digest under the same version).
func TestOfficialPackageRecordsThisCode(t *testing.T) {
	r := readOfficialPackage()
	if !regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`).MatchString(r.Version) {
		t.Fatalf("official_package.json: version %q is not MAJOR.MINOR.PATCH", r.Version)
	}
	if got := officialPackageDigest(t); got != r.Digest {
		t.Fatalf("the code the official voice package ports (server/internal/modules/voice, its prompts and locales) changed "+
			"since official_package.json was written: the package (nwverse/persona-extensions, extensions/voice) at version "+
			"%s does not carry it. Set \"digest\" to %q and raise \"version\" above %s: a port of this revision is published "+
			"under exactly that version, and hubs run this built-in module in place of an installed official package older "+
			"than it (docs/assistant/voice.md, \"The official package and this module\")", r.Version, got, r.Version)
	}
	if OfficialPackageVersion() != r.Version {
		t.Fatal("OfficialPackageVersion does not read the record")
	}
}
