package secondopinionadapt_test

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

	secondopinion "github.com/nwverse/persona/server/extensions/second-opinion"
	"github.com/nwverse/persona/server/internal/assistant/secondopinionadapt"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/extwire"
)

const reviewAdmin = "/api/v1/extensions/" + secondopinionadapt.ID + "/-/"

func checkReview(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}

func reviewPackage(test *testing.T) string {
	test.Helper()
	source, bundle := test.TempDir(), test.TempDir()
	for _, dir := range []string{"extensions/second-opinion", "cmd/second-opinion"} {
		checkReview(test, os.CopyFS(filepath.Join(source, dir), os.DirFS(filepath.Join("../../..", dir))))
	}
	sdk, err := filepath.Abs("../../../../sdk/go")
	checkReview(test, err)
	module := fmt.Sprintf("module github.com/nwverse/persona/server\n\ngo 1.27.1\nrequire github.com/nwverse/persona/sdk/go v0.0.0\nreplace github.com/nwverse/persona/sdk/go => %q\n", sdk)
	checkReview(test, os.WriteFile(filepath.Join(source, "go.mod"), []byte(module), 0600))
	binary := filepath.Join(bundle, secondopinionadapt.ID)
	args := []string{"build"}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, option := range info.Settings {
			if option.Key == "-race" && option.Value == "true" {
				args = append(args, "-race")
			}
		}
	}
	build := exec.CommandContext(test.Context(), "go", append(args, "-o", binary, "./cmd/second-opinion")...)
	build.Dir, build.Env = source, append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		test.Fatalf("standalone build: %v: %s", err, output)
	}
	manifest, err := exec.CommandContext(test.Context(), binary, "manifest").Output()
	checkReview(test, err)
	if !bytes.Equal(manifest, secondopinion.Manifest) {
		test.Fatal("standalone manifest differs from the built-in")
	}
	manifest, err = extension.PackagedManifest(manifest, false)
	checkReview(test, err)
	checkReview(test, os.WriteFile(filepath.Join(bundle, extension.ManifestFile), manifest, 0600))
	locales := filepath.Join(bundle, extension.L10nDir)
	checkReview(test, os.Mkdir(locales, 0700))
	for lang, raw := range secondopinion.Locales {
		checkReview(test, os.WriteFile(filepath.Join(locales, lang+".json"), raw, 0600))
	}
	return bundle
}

func reviewMarket(test *testing.T, database *db.DB, bundle string) string {
	test.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	checkReview(test, err)
	previous := extension.Official
	test.Cleanup(func() { extension.Official = previous })
	extension.Official = extension.OfficialMarket{Spec: "github:example/reviews", SigningKey: extension.FormatSigningKey(public)}
	assets := test.TempDir()
	server := httptest.NewTLSServer(http.FileServer(http.Dir(assets)))
	test.Cleanup(server.Close)
	ca := filepath.Join(test.TempDir(), "ca.pem")
	checkReview(test, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600))
	const id = "official"
	manifest, err := os.ReadFile(filepath.Join(bundle, extension.ManifestFile))
	checkReview(test, err)
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	writer.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.BestSpeed)
	})
	checkReview(test, writer.AddFS(os.DirFS(bundle)))
	checkReview(test, writer.Close())
	checkReview(test, os.WriteFile(filepath.Join(assets, id+".zip"), archive.Bytes(), 0600))
	pkg := extension.MarketPackage{Platforms: []string{extension.Platform()}, URL: server.URL + "/" + id + ".zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())), Size: int64(archive.Len())}
	payload, err := json.Marshal(extension.MarketIndex{MarketVersion: 1, Name: id, Extensions: []extension.MarketEntry{{Manifest: manifest, Packages: []extension.MarketPackage{pkg}}}})
	checkReview(test, err)
	index, err := extension.SignCatalog(payload, private)
	checkReview(test, err)
	verified, err := extension.ParseCatalog(index, extension.Official.SigningKey)
	checkReview(test, err)
	if len(verified.Index.Extensions) != 1 || verified.SignedBy != extension.Official.SigningKey {
		test.Fatalf("invalid %s catalog: %v", id, verified.Warnings)
	}
	now := time.Now()
	checkReview(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: id, Spec: extension.Official.Spec + "@" + id, SigningKey: extension.Official.SigningKey, Index: index, FetchedAt: &now, AddedAt: now}))
	// The same archive from a different publisher must never serve the alias.
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	checkReview(test, err)
	other, err := extension.SignCatalog(payload, priv)
	checkReview(test, err)
	checkReview(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: "community", Spec: "github:example/community", TrustedKeys: []string{extension.FormatSigningKey(pub)}, Index: other, FetchedAt: &now, AddedAt: now}))
	return ca
}

type marketClient struct{ host *extmgr.Manager }

func (client *marketClient) admin(test *testing.T, method, path, body string, status int) []byte {
	test.Helper()
	req := httptest.NewRequestWithContext(test.Context(), method, path, strings.NewReader(body))
	req.Header.Set(extwire.HeaderOwner, "1")
	req.Header.Set(extwire.HeaderRole, "full")
	reply := httptest.NewRecorder()
	client.host.ServeHTTP(reply, req)
	if reply.Code != status {
		test.Fatalf("%s %s: %d want %d: %.500s", method, path, reply.Code, status, reply.Body.String())
	}
	return reply.Body.Bytes()
}

func (client *marketClient) preview(test *testing.T, market string, status int) extension.Preview {
	test.Helper()
	var preview extension.Preview
	raw := client.admin(test, "POST", "/api/v1/extensions/-/catalog/preview", fmt.Sprintf(`{"market":%q,"extension":%q}`, market, secondopinionadapt.ID), status)
	if status == 200 {
		checkReview(test, json.Unmarshal(raw, &preview))
		if preview.ID == "" || preview.Digest == "" || preview.Market != market {
			test.Fatalf("invalid market preview: %.500s", raw)
		}
	}
	return preview
}

func (client *marketClient) install(test *testing.T, market string) {
	test.Helper()
	preview := client.preview(test, market, 200)
	if preview.Upgrade {
		test.Fatal("fresh install offered a handoff")
	}
	client.admin(test, "POST", "/api/v1/extensions/-/install", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest), 200)
}

func (client *marketClient) handoff(test *testing.T) {
	test.Helper()
	preview := client.preview(test, "official", 200)
	if !preview.Upgrade || preview.MorePermissions || preview.Manifest.ID != secondopinionadapt.ID || !preview.Manifest.Runtime.HTTP {
		test.Fatal("same-source package changed permissions or runtime shape")
	}
	client.admin(test, "POST", reviewAdmin+"upgrade", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest), 200)
}
