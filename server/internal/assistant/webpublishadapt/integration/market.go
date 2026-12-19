package integration

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extwire"
)

func SignedMarket(test *testing.T, database *db.DB, root, program string) string {
	test.Helper()
	source, bundle := test.TempDir(), test.TempDir()
	for _, dir := range []string{"extensions/" + program, "cmd/" + program} {
		Check(test, os.CopyFS(filepath.Join(source, dir), os.DirFS(filepath.Join(root, dir))))
	}
	sdk, err := filepath.Abs(filepath.Join(root, "../sdk/go"))
	Check(test, err)
	module := fmt.Sprintf("module github.com/nwverse/persona/server\n\ngo 1.27.1\nrequire github.com/nwverse/persona/sdk/go v0.0.0\nreplace github.com/nwverse/persona/sdk/go => %q\n", sdk)
	Check(test, os.WriteFile(filepath.Join(source, "go.mod"), []byte(module), 0600))
	binary := filepath.Join(bundle, program)
	args := []string{"build"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, option := range info.Settings {
			if option.Key == "-race" && option.Value == "true" {
				args = append(args, "-race")
			}
		}
	}
	build := exec.CommandContext(test.Context(), "go", append(args, "-o", binary, "./cmd/"+program)...)
	build.Dir, build.Env = source, append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		test.Fatalf("standalone build: %v: %s", err, output)
	}
	manifest, err := exec.CommandContext(test.Context(), binary, "manifest").Output()
	Check(test, err)
	want, err := os.ReadFile(filepath.Join(source, "extensions", program, "manifest.json"))
	Check(test, err)
	if !bytes.Equal(manifest, want) {
		test.Fatal("standalone manifest differs from the built-in")
	}
	manifest, err = extension.PackagedManifest(manifest, false)
	Check(test, err)
	Check(test, os.WriteFile(filepath.Join(bundle, extension.ManifestFile), manifest, 0600))
	Check(test, os.CopyFS(filepath.Join(bundle, extension.L10nDir), os.DirFS(filepath.Join(source, "extensions", program, "locales"))))
	public, private, err := ed25519.GenerateKey(rand.Reader)
	Check(test, err)
	previous := extension.Official
	test.Cleanup(func() { extension.Official = previous })
	extension.Official = extension.OfficialMarket{Spec: "github:example/pages", SigningKey: extension.FormatSigningKey(public)}
	assets := test.TempDir()
	server := httptest.NewTLSServer(http.FileServer(http.Dir(assets)))
	test.Cleanup(server.Close)
	ca := filepath.Join(test.TempDir(), "ca.pem")
	Check(test, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600))
	const id = "official"
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	writer.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	Check(test, writer.AddFS(os.DirFS(bundle)))
	Check(test, writer.Close())
	Check(test, os.WriteFile(filepath.Join(assets, id+".zip"), archive.Bytes(), 0600))
	pkg := extension.MarketPackage{Platforms: []string{extension.Platform()}, URL: server.URL + "/" + id + ".zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())), Size: int64(archive.Len())}
	payload, err := json.Marshal(extension.MarketIndex{MarketVersion: 1, Name: id, Extensions: []extension.MarketEntry{{Manifest: manifest, Packages: []extension.MarketPackage{pkg}}}})
	Check(test, err)
	index, err := extension.SignCatalog(payload, private)
	Check(test, err)
	verified, err := extension.ParseCatalog(index, extension.Official.SigningKey)
	Check(test, err)
	if len(verified.Index.Extensions) != 1 || verified.SignedBy != extension.Official.SigningKey {
		test.Fatalf("invalid %s catalog: %v", id, verified.Warnings)
	}
	now := time.Now()
	Check(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: id, Spec: extension.Official.Spec + "@" + id, SigningKey: extension.Official.SigningKey, Index: index, FetchedAt: &now, AddedAt: now}))
	// Identical manifest and executable, signed by a different market.
	other, signing, err := ed25519.GenerateKey(rand.Reader)
	Check(test, err)
	foreign, err := extension.SignCatalog(payload, signing)
	Check(test, err)
	Check(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: "community", Spec: "github:example/community", TrustedKeys: []string{extension.FormatSigningKey(other)}, Index: foreign, FetchedAt: &now, AddedAt: now}))
	return ca
}

func Admin(test *testing.T, host *extmgr.Manager, method, path, body string, status int) []byte {
	test.Helper()
	req := httptest.NewRequestWithContext(test.Context(), method, path, strings.NewReader(body))
	req.Header.Set(extwire.HeaderOwner, "1")
	req.Header.Set(extwire.HeaderRole, "full")
	reply := httptest.NewRecorder()
	host.ServeHTTP(reply, req)
	if reply.Code != status {
		test.Fatalf("%s %s: %d want %d: %.500s", method, path, reply.Code, status, reply.Body.String())
	}
	return reply.Body.Bytes()
}

func Install(test *testing.T, host *extmgr.Manager, program, market string) {
	test.Helper()
	var preview extension.Preview
	raw := Admin(test, host, "POST", "/api/v1/extensions/-/catalog/preview", fmt.Sprintf(`{"market":%q,"extension":%q}`, market, program), 200)
	Check(test, json.Unmarshal(raw, &preview))
	if preview.Upgrade || preview.Market != market || preview.Manifest.ID != program || preview.Digest == "" {
		test.Fatal("expected a new package")
	}
	Admin(test, host, "POST", "/api/v1/extensions/-/install", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest), 200)
}
