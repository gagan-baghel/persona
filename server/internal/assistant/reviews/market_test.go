package reviews

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	weeklyreview "github.com/nwverse/persona/server/extensions/weekly-review"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const weeklyAdmin = "/api/v1/extensions/" + WeeklyID + "/-/"

// raceEnabled is set by race_test.go. The standalone worker is built with -race only when this test binary is: -race
// needs cgo, and a machine without a C compiler (CGO_ENABLED=0) runs the tests without it.
var raceEnabled bool

func checkWeekly(test *testing.T, err error) {
	test.Helper()
	if err != nil {
		test.Fatal(err)
	}
}

func weeklyPackage(test *testing.T) string {
	test.Helper()
	source, bundle := test.TempDir(), test.TempDir()
	for _, dir := range []string{"extensions/weekly-review", "cmd/weekly-review"} {
		checkWeekly(test, os.CopyFS(filepath.Join(source, dir), os.DirFS(filepath.Join("../../..", dir))))
	}
	sdk, err := filepath.Abs("../../../../sdk/go")
	checkWeekly(test, err)
	module := fmt.Sprintf("module github.com/nwverse/persona/server\n\ngo 1.27.1\nrequire github.com/nwverse/persona/sdk/go v0.0.0\nreplace github.com/nwverse/persona/sdk/go => %q\n", sdk)
	checkWeekly(test, os.WriteFile(filepath.Join(source, "go.mod"), []byte(module), 0600))
	binary := filepath.Join(bundle, WeeklyID)
	args := []string{"build"}
	if raceEnabled {
		args = append(args, "-race")
	}
	build := exec.CommandContext(test.Context(), "go", append(args, "-o", binary, "./cmd/weekly-review")...)
	build.Dir, build.Env = source, append(os.Environ(), "GOWORK=off", "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		test.Fatalf("standalone build: %v: %s", err, output)
	}
	manifest, err := exec.CommandContext(test.Context(), binary, "manifest").Output()
	checkWeekly(test, err)
	if !bytes.Equal(manifest, weeklyreview.Manifest) {
		test.Fatal("standalone manifest differs from the built-in")
	}
	manifest, err = extension.PackagedManifest(manifest, false)
	checkWeekly(test, err)
	checkWeekly(test, os.WriteFile(filepath.Join(bundle, extension.ManifestFile), manifest, 0600))
	locales := filepath.Join(bundle, extension.L10nDir)
	checkWeekly(test, os.Mkdir(locales, 0700))
	for lang, raw := range weeklyreview.Locales {
		checkWeekly(test, os.WriteFile(filepath.Join(locales, lang+".json"), raw, 0600))
	}
	return bundle
}

func weeklyMarket(test *testing.T, database *db.DB, bundle string, negatives bool) string {
	test.Helper()
	ca, _ := weeklyMarketServer(test, database, bundle, negatives)
	return ca
}

func weeklyMarketServer(test *testing.T, database *db.DB, bundle string, negatives bool) (string, func()) {
	test.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	checkWeekly(test, err)
	previous := extension.Official
	test.Cleanup(func() { extension.Official = previous })
	extension.Official = extension.OfficialMarket{Spec: "github:example/reviews", SigningKey: extension.FormatSigningKey(public)}
	assets := test.TempDir()
	server := httptest.NewTLSServer(http.FileServer(http.Dir(assets)))
	test.Cleanup(server.Close)
	ca := filepath.Join(test.TempDir(), "ca.pem")
	checkWeekly(test, os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600))
	stage := func(id string, manifest []byte) ([]byte, []byte) {
		test.Helper()
		checkWeekly(test, os.WriteFile(filepath.Join(bundle, extension.ManifestFile), manifest, 0600))
		var archive bytes.Buffer
		writer := zip.NewWriter(&archive)
		writer.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
			return flate.NewWriter(out, flate.BestSpeed)
		})
		checkWeekly(test, writer.AddFS(os.DirFS(bundle)))
		checkWeekly(test, writer.Close())
		checkWeekly(test, os.WriteFile(filepath.Join(assets, id+".zip"), archive.Bytes(), 0600))
		pkg := extension.MarketPackage{Platforms: []string{extension.Platform()}, URL: server.URL + "/" + id + ".zip", SHA256: fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())), Size: int64(archive.Len())}
		payload, err := json.Marshal(extension.MarketIndex{MarketVersion: 1, Name: id, Extensions: []extension.MarketEntry{{Manifest: manifest, Packages: []extension.MarketPackage{pkg}}}})
		checkWeekly(test, err)
		index, err := extension.SignCatalog(payload, private)
		checkWeekly(test, err)
		verified, err := extension.ParseCatalog(index, extension.Official.SigningKey)
		checkWeekly(test, err)
		if len(verified.Index.Extensions) != 1 || verified.SignedBy != extension.Official.SigningKey {
			test.Fatalf("invalid %s catalog: %v", id, verified.Warnings)
		}
		now := time.Now()
		checkWeekly(test, database.PutExtensionMarket(test.Context(), extension.MarketRecord{ID: id, Spec: extension.Official.Spec + "@" + id, SigningKey: extension.Official.SigningKey, Index: index, FetchedAt: &now, AddedAt: now}))
		return payload, archive.Bytes()
	}
	manifest, err := os.ReadFile(filepath.Join(bundle, extension.ManifestFile))
	checkWeekly(test, err)
	payload, archive := stage("official", manifest)
	if negatives {
		registry := loadWeekly(test, database)
		if _, err := registry.AddDevContext(test.Context(), bundle, nil, nil); !errors.Is(err, extension.ErrIdentity) {
			test.Errorf("same-ID development package: %v", err)
		}
		if _, err := registry.Preview(test.Context(), "dir:"+bundle, WeeklyID); !errors.Is(err, extension.ErrIdentity) {
			test.Fatalf("same-ID directory: %v", err)
		}
		for _, upgrade := range []string{"", WeeklyID} {
			if _, err := registry.PreviewUpload(test.Context(), "reviews.zip", bytes.NewReader(archive), upgrade); !errors.Is(err, extension.ErrIdentity) {
				test.Errorf("same-ID upload (upgrade %q): %v", upgrade, err)
			}
		}
		unsigned, err := extension.ParseCatalog(payload, "")
		checkWeekly(test, err)
		market := &extension.Market{Spec: extension.MarketSpec{Kind: "github", Owner: "example", Repo: "other"}, Client: server.Client()}
		if _, err := registry.PreviewMarket(test.Context(), market, "other", &unsigned.Index.Extensions[0], WeeklyID); !errors.Is(err, extension.ErrIdentity) {
			test.Fatalf("unsigned same-ID catalog: %v", err)
		}
		other, wrong, err := ed25519.GenerateKey(rand.Reader)
		checkWeekly(test, err)
		signed, err := extension.SignCatalog(payload, wrong)
		checkWeekly(test, err)
		if _, err := extension.ParseCatalog(signed, extension.Official.SigningKey); !errors.Is(err, extension.ErrCatalogUnverified) {
			test.Fatalf("wrong signing identity: %v", err)
		}
		market.Spec.Repo, market.TrustedKey = "reviews", extension.FormatSigningKey(other)
		mismatched, err := extension.ParseCatalog(signed, market.TrustedKey)
		checkWeekly(test, err)
		var problem *i18n.Message
		if _, err := registry.PreviewMarket(test.Context(), market, "official", &mismatched.Index.Extensions[0], WeeklyID); !errors.As(err, &problem) || problem.Key != "extension-market_security.signature" {
			test.Fatalf("mismatched official key: %v", err)
		}
		stage("grants", bytes.Replace(manifest, []byte(`"notify"`), []byte(`"notify", "kb.read"`), 1))
		stage("removed", bytes.Replace(manifest, []byte(`"reviews"`), []byte(`"other"`), 1))
		checkWeekly(test, os.WriteFile(filepath.Join(bundle, extension.ManifestFile), manifest, 0600))
	}
	putLegacy(test, database, "extension_sandbox", json.RawMessage(`{"seeded":true,"on":{"weekly-review":false}}`))
	return ca, server.Close
}

func (client *weeklyClient) admin(test *testing.T, method, path, body string, status int) []byte {
	test.Helper()
	req := httptest.NewRequestWithContext(test.Context(), method, path, strings.NewReader(body))
	req.Header.Set(extwire.HeaderOwner, "1")
	req.Header.Set(extwire.HeaderRole, "full")
	reply := httptest.NewRecorder()
	client.host.(http.Handler).ServeHTTP(reply, req)
	if reply.Code != status {
		test.Fatalf("%s %s: %d want %d: %.500s", method, path, reply.Code, status, reply.Body.String())
	}
	return reply.Body.Bytes()
}

func (client *weeklyClient) preview(test *testing.T, market string, status int) extension.Preview {
	test.Helper()
	var preview extension.Preview
	raw := client.admin(test, "POST", "/api/v1/extensions/-/catalog/preview", fmt.Sprintf(`{"market":%q,"extension":%q}`, market, WeeklyID), status)
	if status == 200 {
		checkWeekly(test, json.Unmarshal(raw, &preview))
		if !preview.Upgrade || preview.ID == "" || preview.Digest == "" || preview.Market != market {
			test.Fatalf("invalid handoff preview: %.500s", raw)
		}
	}
	return preview
}

func (client *weeklyClient) handoff(test *testing.T) {
	test.Helper()
	preview := client.preview(test, "official", 200)
	if preview.MorePermissions || preview.Manifest.ID != WeeklyID || !preview.Manifest.Runtime.HTTP {
		test.Fatal("same-source package changed permissions or runtime shape")
	}
	client.admin(test, "POST", weeklyAdmin+"upgrade", fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview.ID, preview.Digest), 200)
}
