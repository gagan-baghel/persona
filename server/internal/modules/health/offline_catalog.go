package health

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const catalogTransferTimeout = 10 * time.Minute

var catalogHTTP = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// The offline catalog's phases (offlineCatalog.phase).
const (
	catalogMissing     = "missing"
	catalogDownloading = "downloading"
	catalogVerifying   = "verifying"
	catalogInstalled   = "installed"
	catalogUpdate      = "update"
	catalogFailed      = "failed"
)

type offlineCatalog struct {
	dir     string
	release catalogRelease
	client  *http.Client
	// freeBytes reads the space left where the library unpacks (New's freeBytes); unknown until New sets it.
	freeBytes func(string) (int64, bool)

	mu        sync.Mutex
	loaded    bool
	installed *installedCatalog
	phase     string // catalogMissing … catalogFailed; "" when none is set
	lowDisk   bool
	cancel    context.CancelFunc
	seal      cipher.AEAD
}

func newOfflineCatalog(dir string) *offlineCatalog {
	return &offlineCatalog{dir: dir, release: freeExerciseDB, client: catalogHTTP, freeBytes: func(string) (int64, bool) { return 0, false }}
}

func (c *offlineCatalog) state() (*installedCatalog, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.load()
	if c.phase != "" {
		return c.installed, c.phase, c.lowDisk
	}
	switch {
	case c.installed == nil:
		return nil, catalogMissing, false
	case c.installed.version == c.release.version:
		return c.installed, catalogInstalled, false
	default:
		return c.installed, catalogUpdate, false
	}
}

// load reads only the active version. Interrupted staging and unreferenced versions never become visible.
func (c *offlineCatalog) load() {
	if c.loaded {
		return
	}
	c.loaded = true
	root, err := os.OpenRoot(c.dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		defer root.Close()
		var active []byte
		active, err = readCatalogFile(root, "active.json", 64)
		if _, statErr := root.Lstat("active.json"); errors.Is(statErr, os.ErrNotExist) {
			return
		}
		var version string
		if err == nil && json.Unmarshal(active, &version) == nil && catalogVersion.MatchString(version) {
			var directory *os.Root
			directory, err = root.OpenRoot(version)
			if err == nil {
				defer directory.Close()
				c.installed, err = readInstalledCatalog(directory, version)
				if err == nil {
					return
				}
			}
		}
	}
	c.phase = catalogFailed
}

func (c *offlineCatalog) start(parent context.Context, enabled func(context.Context) bool, changed func()) {
	c.mu.Lock()
	c.load()
	if c.cancel != nil || c.installed != nil && c.installed.version == c.release.version && c.phase != catalogFailed || !enabled(parent) {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(parent, catalogTransferTimeout)
	c.cancel, c.phase, c.lowDisk = cancel, catalogDownloading, false
	c.mu.Unlock()

	changed()
	go func() {
		defer cancel()
		err := c.install(ctx, enabled, func() {
			c.mu.Lock()
			c.phase = catalogVerifying
			c.mu.Unlock()
			changed()
		})
		c.mu.Lock()
		c.cancel = nil
		c.phase, c.lowDisk = "", false
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(ctx.Err(), context.Canceled) {
			c.phase, c.lowDisk = catalogFailed, errors.Is(err, errCatalogDisk)
		}
		c.mu.Unlock()
		changed()
	}()
}

func (c *offlineCatalog) cancelTransfer() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		c.cancel()
	}
}

func (c *offlineCatalog) install(ctx context.Context, enabled func(context.Context) bool, verifying func()) error {
	if err := os.MkdirAll(c.dir, 0700); err != nil {
		return err
	}
	if unfinished, err := os.ReadDir(c.dir); err == nil {
		for _, previous := range unfinished {
			if previous.IsDir() && strings.HasPrefix(previous.Name(), ".stage-") {
				_ = os.RemoveAll(filepath.Join(c.dir, previous.Name()))
			}
		}
	}
	stage, err := os.MkdirTemp(c.dir, ".stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	directory := filepath.Join(stage, "pack")
	if err := os.Mkdir(directory, 0700); err != nil {
		return err
	}
	file, err := os.Create(filepath.Join(stage, "archive.tar.gz"))
	if err != nil {
		return err
	}
	defer file.Close()
	pack, err := downloadCatalog(ctx, c.client, c.release, c.freeBytes, file, directory, verifying)
	if err != nil {
		return err
	}
	version, err := json.Marshal(pack.version)
	if err != nil {
		return err
	}
	pointer := filepath.Join(stage, "active.json")
	if err := os.WriteFile(pointer, version, 0600); err != nil {
		return err
	}
	current := filepath.Join(c.dir, pack.version)
	previous, err := c.activate(ctx, enabled, pack, directory, current, pointer)
	if err == nil && previous != nil && previous.version != pack.version {
		// The old directory is unreachable after the active pointer changes.
		_ = os.RemoveAll(filepath.Join(c.dir, previous.version))
	}
	return err
}

func (c *offlineCatalog) activate(ctx context.Context, enabled func(context.Context) bool, pack *installedCatalog, stage, current, pointer string) (*installedCatalog, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil || !enabled(ctx) {
		return nil, context.Canceled
	}
	previous := c.installed
	if previous != nil && previous.version == pack.version {
		return nil, nil
	}
	// A version left behind by an interrupted activation was never made active.
	if err := os.RemoveAll(current); err != nil {
		return nil, err
	}
	if err := os.Rename(stage, current); err != nil {
		return nil, err
	}
	if err := os.Rename(pointer, filepath.Join(c.dir, "active.json")); err != nil {
		_ = os.RemoveAll(current)
		return nil, err
	}
	c.installed, c.seal = pack, nil
	return previous, nil
}

func (c *offlineCatalog) uninstall() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cancel != nil {
		return false
	}
	// Remove the pointer first so a restart during deletion cannot reopen a partial package.
	if err := os.Remove(filepath.Join(c.dir, "active.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	c.loaded, c.installed, c.seal, c.lowDisk = true, nil, nil, false
	if err := os.RemoveAll(c.dir); err != nil {
		c.phase = catalogFailed
		return false
	}
	c.phase = ""
	return true
}

func (c *offlineCatalog) image(pack *installedCatalog, ref string) ([]byte, image.Config, error) {
	digest, ok := pack.images[ref]
	if !ok || !validCatalogImage(ref) {
		return nil, image.Config{}, errCatalogPack
	}
	root, err := os.OpenRoot(c.dir)
	if err != nil {
		return nil, image.Config{}, err
	}
	defer root.Close()
	data, err := readCatalogFile(root, filepath.Join(pack.version, "images", filepath.FromSlash(ref)), catalogImageLimit)
	if err != nil || sha256.Sum256(data) != digest {
		return nil, image.Config{}, errCatalogPack
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 4096 || config.Height > 4096 {
		return nil, image.Config{}, errCatalogPack
	}
	return data, config, nil
}

const catalogMediaTTL = 5 * time.Minute

type catalogMediaToken struct {
	Ref     string
	Expires int64
}

func (c *offlineCatalog) signMedia(pack *installedCatalog, ref string, now time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.installed != pack {
		return ""
	}
	if c.seal == nil {
		key := make([]byte, 32)
		rand.Read(key)
		block, _ := aes.NewCipher(key)
		c.seal, _ = cipher.NewGCMWithRandomNonce(block)
	}
	raw, _ := json.Marshal(catalogMediaToken{Ref: ref, Expires: now.Add(catalogMediaTTL).Unix()})
	return base64.RawURLEncoding.EncodeToString(c.seal.Seal(nil, nil, raw, nil))
}

func (c *offlineCatalog) openMedia(token string, now time.Time) (*installedCatalog, string) {
	if len(token) > 512 {
		return nil, ""
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil {
		return nil, ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.installed == nil || c.seal == nil {
		return nil, ""
	}
	plain, err := c.seal.Open(nil, nil, raw, nil)
	var media catalogMediaToken
	if err != nil || json.Unmarshal(plain, &media) != nil || now.Unix() >= media.Expires {
		return nil, ""
	}
	return c.installed, media.Ref
}
