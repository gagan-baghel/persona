package extension

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

type failNextPutStore struct {
	*memStore
	fail atomic.Bool
}

func (s *failNextPutStore) PutExtension(ctx context.Context, r Record) error {
	if s.fail.CompareAndSwap(true, false) {
		return errors.New("injected store write failure")
	}
	return s.memStore.PutExtension(ctx, r)
}

func (s *failNextPutStore) PutExtensionPlan(ctx context.Context, rows []Record) error {
	if s.fail.CompareAndSwap(true, false) {
		return errors.New("injected store write failure")
	}
	return s.memStore.PutExtensionPlan(ctx, rows)
}

func writeRebindArchive(t *testing.T, id, version, script string) (string, []byte, []byte) {
	t.Helper()
	dir := t.TempDir()
	writePackage(t, dir, func(m map[string]any) {
		m["id"] = id
		m["version"] = version
	})
	raw, err := os.ReadFile(ManifestPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	archive := tarGz(t, map[string]string{ManifestFile: string(raw), "bin/notes": script})
	filePath := filepath.Join(t.TempDir(), id+"-"+version+".tar.gz")
	if err := os.WriteFile(filePath, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	return filePath, raw, archive
}

func rebindMarketFixture(t *testing.T, id, version, script string) (*Market, *MarketEntry, string) {
	t.Helper()
	_, raw, archive := writeRebindArchive(t, id, version, script)
	sum := sha256.Sum256(archive)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(archive)
	}))
	t.Cleanup(srv.Close)
	spec, err := ParseMarket(srv.URL + "/index.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	entry := &MarketEntry{
		Manifest: raw,
		Parsed:   m,
		Packages: []MarketPackage{{URL: srv.URL + "/pkg.tar.gz", SHA256: hex.EncodeToString(sum[:])}},
	}
	httpsSource := srv.URL + "/pkg.tar.gz#sha256=" + hex.EncodeToString(sum[:])
	return &Market{Spec: spec, Client: srv.Client()}, entry, httpsSource
}

func TestSameVersionMarketRebind(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newTestRegistry(t)

	// Install 0.9.0 from a directory and upgrade to 1.0.0 from a file archive so both a prior version dir and config exist.
	v090 := t.TempDir()
	writePackage(t, v090, func(m map[string]any) {
		m["id"] = "example-ext"
		m["version"] = "0.9.0"
	})
	pv, err := r.Preview(ctx, "dir:"+v090, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Install(ctx, pv.ID, pv.Digest, "cli"); err != nil {
		t.Fatal(err)
	}
	v100File, _, _ := writeRebindArchive(t, "example-ext", "1.0.0", "#!/bin/sh\n# local-copy\n")
	pv, err = r.Preview(ctx, "file:"+v100File, "example-ext")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Upgrade(ctx, "example-ext", pv.ID, pv.Digest, "cli"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetConfig(ctx, "example-ext", []byte(`{"folders":["a"]}`), "cli"); err != nil {
		t.Fatal(err)
	}

	mkA, entryA, _ := rebindMarketFixture(t, "example-ext", "1.0.0", "#!/bin/sh\n# market-copy\n")
	mkB, entryB, _ := rebindMarketFixture(t, "example-ext", "1.0.0", "#!/bin/sh\n# other-market\n")
	pvA, err := r.PreviewMarket(ctx, mkA, "market-a", entryA, "example-ext")
	if err != nil {
		t.Fatalf("same-version non-market -> market preview failed: %v", err)
	}
	if !pvA.Upgrade || pvA.From != "1.0.0" {
		t.Fatalf("unexpected preview metadata: upgrade=%v from=%q", pvA.Upgrade, pvA.From)
	}
	pvB, err := r.PreviewMarket(ctx, mkB, "market-b", entryB, "example-ext")
	if err != nil {
		t.Fatalf("second preview before commit failed: %v", err)
	}

	got, err := r.Upgrade(ctx, "example-ext", pvA.ID, pvA.Digest, "cli")
	if err != nil {
		t.Fatalf("same-version market rebind failed: %v", err)
	}
	if got.Record.Origin != "market:market-a/example-ext" || got.Record.Version != "1.0.0" {
		t.Fatalf("unexpected rebound record: origin=%q version=%q", got.Record.Origin, got.Record.Version)
	}
	if string(got.Record.Config) != `{"folders":["a"]}` {
		t.Fatalf("saved config drifted: %s", got.Record.Config)
	}
	if got.Record.PreviousVersion != "" || got.Record.PreviousOrigin != "" || got.Record.PreviousMarketKey != "" || got.Record.PreviousID != "" {
		t.Fatalf("expected rollback fields cleared on same-version rebind: %+v", got.Record)
	}
	binPath := filepath.Join(r.installedDir("example-ext", "1.0.0"), "bin", "notes")
	body, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("active version directory missing after rebind: %v", err)
	}
	if !strings.Contains(string(body), "# market-copy") {
		t.Fatalf("expected replaced market package contents, got %q", string(body))
	}
	if _, err := os.Stat(r.installedDir("example-ext", "0.9.0")); !os.IsNotExist(err) {
		t.Fatalf("expected superseded 0.9.0 dir to be pruned, stat err=%v", err)
	}
	if ver, builtin, ok := r.RollbackTargetFor(got); ok {
		t.Fatalf("expected no rollback target after same-version rebind, got (%q, %v)", ver, builtin)
	}
	if _, err := r.Rollback(ctx, "example-ext", "cli"); err == nil {
		t.Fatal("expected rollback after same-version rebind to be rejected")
	}
	bodyAfter, err := os.ReadFile(binPath)
	if err != nil || !strings.Contains(string(bodyAfter), "# market-copy") {
		t.Fatalf("rejected rollback altered active dir: err=%v body=%q", err, string(bodyAfter))
	}
	if _, err := r.Upgrade(ctx, "example-ext", pvB.ID, pvB.Digest, "cli"); err == nil {
		t.Fatal("expected concurrent same-version market preview to be rejected after origin bound to market-a")
	}
}

func TestSameVersionMarketRebindRejections(t *testing.T) {
	ctx := context.Background()
	r, store, _ := newTestRegistry(t)
	v100Dir := t.TempDir()
	writePackage(t, v100Dir, func(m map[string]any) {
		m["id"] = "example-ext"
		m["version"] = "1.0.0"
	})
	v100File, _, _ := writeRebindArchive(t, "example-ext", "1.0.0", "#!/bin/sh\n# file-copy\n")
	pv, err := r.Preview(ctx, "file:"+v100File, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Install(ctx, pv.ID, pv.Digest, "cli"); err != nil {
		t.Fatal(err)
	}

	mkDown, entryDown, _ := rebindMarketFixture(t, "example-ext", "0.9.0", "#!/bin/sh\n")
	if _, err := r.PreviewMarket(ctx, mkDown, "market-a", entryDown, "example-ext"); err == nil {
		t.Fatal("expected non-market 1.0.0 -> market 0.9.0 downgrade to be rejected")
	}
	mkSame, entrySame, httpsSame := rebindMarketFixture(t, "example-ext", "1.0.0", "#!/bin/sh\n")
	if _, err := r.PreviewMarket(ctx, mkSame, "", entrySame, "example-ext"); err == nil {
		t.Fatal("expected empty market ID same-version rebind to be rejected")
	}
	if _, err := r.Preview(ctx, "file:"+v100File, "example-ext"); err == nil {
		t.Fatal("expected same-version file: upgrade to be rejected")
	}
	if _, err := r.Preview(ctx, "dir:"+v100Dir, "example-ext"); err == nil {
		t.Fatal("expected same-version dir: upgrade to be rejected")
	}
	prevTransport := fetchTransport
	fetchTransport = mkSame.Client.Transport
	t.Cleanup(func() { fetchTransport = prevTransport })
	if _, err := r.Preview(ctx, httpsSame, "example-ext"); err == nil {
		t.Fatal("expected same-version https: upgrade to be rejected")
	}

	// Attached package cannot rebind while attached.
	r.mu.Lock()
	r.extensions["example-ext"].Record.Remote = &Remote{RPCSocket: "/tmp/example.sock", Package: true}
	r.mu.Unlock()
	if _, err := r.PreviewMarket(ctx, mkSame, "market-a", entrySame, "example-ext"); err == nil {
		t.Fatal("expected attached package same-version market rebind to be rejected")
	}
	r.mu.Lock()
	r.extensions["example-ext"].Record.Remote = nil
	r.mu.Unlock()

	// Once bound to a market, same-version re-upgrade is rejected for both the same market and another market.
	pv, err = r.PreviewMarket(ctx, mkSame, "market-a", entrySame, "example-ext")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Upgrade(ctx, "example-ext", pv.ID, pv.Digest, "cli"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PreviewMarket(ctx, mkSame, "market-a", entrySame, "example-ext"); err == nil {
		t.Fatal("expected same-market 1.0.0 -> 1.0.0 re-upgrade to be rejected")
	}
	if _, err := r.PreviewMarket(ctx, mkSame, "market-b", entrySame, "example-ext"); err == nil {
		t.Fatal("expected cross-market 1.0.0 -> 1.0.0 re-upgrade to be rejected")
	}
	// Defensive guard: a row carrying PreviousVersion == Version still refuses rollback.
	store.mu.Lock()
	row := store.rows["example-ext"]
	row.PreviousVersion, row.PreviousOrigin = "1.0.0", "file:"+v100File
	store.rows["example-ext"] = row
	store.mu.Unlock()
	r.mu.Lock()
	r.extensions["example-ext"].Record.PreviousVersion = "1.0.0"
	r.extensions["example-ext"].Record.PreviousOrigin = "file:" + v100File
	snap := snapshotExtension(r.extensions["example-ext"])
	r.mu.Unlock()
	if _, _, ok := r.RollbackTargetFor(snap); ok {
		t.Fatal("expected RollbackTargetFor to reject PreviousVersion == Version")
	}
	if _, err := r.Rollback(ctx, "example-ext", "cli"); err == nil {
		t.Fatal("expected Rollback to reject PreviousVersion == Version")
	}
}

func TestSameVersionMarketRebindRestoresOnCommitFailure(t *testing.T) {
	ctx := context.Background()
	base := newMemStore()
	store := &failNextPutStore{memStore: base}
	r := NewRegistry(t.TempDir(), store, rot13{}, 202611100000)

	v100File, _, _ := writeRebindArchive(t, "example-ext", "1.0.0", "#!/bin/sh\n# local-copy\n")
	pv, err := r.Preview(ctx, "file:"+v100File, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Install(ctx, pv.ID, pv.Digest, "cli"); err != nil {
		t.Fatal(err)
	}
	mk, entry, _ := rebindMarketFixture(t, "example-ext", "1.0.0", "#!/bin/sh\n# market-copy\n")
	pv, err = r.PreviewMarket(ctx, mk, "market-a", entry, "example-ext")
	if err != nil {
		t.Fatal(err)
	}
	store.fail.Store(true)
	if _, err := r.Upgrade(ctx, "example-ext", pv.ID, pv.Digest, "cli"); err == nil {
		t.Fatal("expected commit failure")
	}
	cur := r.Get("example-ext")
	if FromMarket(cur.Record.Origin) != "" {
		t.Fatalf("origin changed despite failed commit: %q", cur.Record.Origin)
	}
	body, err := os.ReadFile(filepath.Join(r.installedDir("example-ext", "1.0.0"), "bin", "notes"))
	if err != nil || !strings.Contains(string(body), "# local-copy") {
		t.Fatalf("original active dir was not restored: err=%v body=%q", err, string(body))
	}
}
