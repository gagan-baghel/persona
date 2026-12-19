package extension

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extwire"
)

// WebSurfaceItem is a local bundle for the read-only, credential-free Web runtime.
type WebSurfaceItem = wire.WebSurfaceItem

const webSurfacesPoint = "web_surfaces"

func init() {
	Points["web_surfaces"] = Point{Name: "web_surfaces", Namespace: "web_surfaces", Version: 1, Item: func(raw json.RawMessage) (string, error) {
		if err := wire.ValidateJSON("WebSurfaceItem", raw); err != nil {
			return "", err
		}
		var item WebSurfaceItem
		if err := json.Unmarshal(raw, &item); err != nil {
			return "", err
		}
		if strings.TrimSpace(item.Name) == "" {
			return string(item.ID), fmt.Errorf("web_surface %s: name must not be blank", item.ID)
		}
		return string(item.ID), checkWebSurfaceDir(item.Dir)
	}}
}

// WebSurfaces are the manifest's declarations in their original order.
func (m *Manifest) WebSurfaces() []WebSurfaceItem {
	var out []WebSurfaceItem
	_ = json.Unmarshal(m.Contributes[webSurfacesPoint], &out)
	return out
}

func checkWebSurfaceDir(dir string) error {
	if !inside(dir) || strings.ContainsAny(dir, ":%") || strings.HasPrefix(dir, ".") || strings.Contains(dir, "/.") {
		return fmt.Errorf("web_surface dir %q: must be a clean package-relative directory", dir)
	}
	// The reviewed Web Bundle tiers keep their own directory and authorization contract.
	if webTierPath(dir) || underFoldedPath("web/static", dir) || underFoldedPath("web/privileged", dir) {
		return fmt.Errorf("web_surface dir %q: overlaps a Web Bundle directory", dir)
	}
	return nil
}

// CheckWebSurfaceFiles discovers a surface in an unpacked directory using the
// same entry and budgets as a shell. The package root and the surface's path
// components must all be physical directories.
func CheckWebSurfaceFiles(item WebSurfaceItem, root string) error {
	_, err := walkWebSurfaceFiles(item, root, false)
	return err
}

// ReadWebSurfaceFiles reads a bounded snapshot without following links.
func ReadWebSurfaceFiles(item WebSurfaceItem, root string) (map[string][]byte, error) {
	return walkWebSurfaceFiles(item, root, true)
}

// ReadWebSurfacePayload has the same local resources as a static Web Bundle.
// The client feeds these bytes to the HTML worker and opaque frame.
func ReadWebSurfacePayload(item WebSurfaceItem, root string) (extwire.WebSurfacePayload, error) {
	files, err := ReadWebSurfaceFiles(item, root)
	if err != nil {
		return extwire.WebSurfacePayload{}, err
	}
	out := extwire.WebSurfacePayload{Entry: "index.html", Assets: map[string]string{}}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		data := string(files[name])
		for _, finding := range scanWebFile(item.Dir, name, data, nil) {
			switch finding.Kind {
			case StaticPrivilegedBridge:
				return extwire.WebSurfacePayload{}, webPackageError("static_bridge", item.Dir+"/"+name)
			case StaticCrossBundle:
				return extwire.WebSurfacePayload{}, webPackageError("cross_bundle", item.Dir+"/"+name)
			}
		}
		if name == out.Entry {
			out.HTML = data
		} else {
			addWebResource(out.Assets, &out.Resources, name, sealedWebFile{body: data, media: sealedWebMediaType(name, data)})
		}
	}
	return out, nil
}

func walkWebSurfaceFiles(item WebSurfaceItem, root string, load bool) (map[string][]byte, error) {
	if err := checkWebSurfaceDir(item.Dir); err != nil {
		return nil, err
	}
	label := "web_surface " + string(item.ID)
	if root == "" {
		return nil, fmt.Errorf("%s: package root is required", label)
	}
	root = filepath.Clean(root)
	info, err := os.Lstat(root)
	if err != nil {
		return nil, fmt.Errorf("%s: package root: %w", label, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: package root must be a directory without symlinks", label)
	}
	pkg, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer pkg.Close()
	actual, err := pkg.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		return nil, fmt.Errorf("%s: package root changed while opening it", label)
	}
	var prefix string
	for part := range strings.SplitSeq(item.Dir, "/") {
		prefix = filepath.Join(prefix, part)
		info, err := pkg.Lstat(prefix)
		if err != nil {
			return nil, fmt.Errorf("%s: dir %s: %w", label, item.Dir, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("%s: dir %s must be a directory without symlinks", label, item.Dir)
		}
	}
	site, err := fs.Sub(pkg.FS(), item.Dir)
	if err != nil {
		return nil, err
	}
	var open func(string) (*os.File, error)
	if load {
		open = func(name string) (*os.File, error) {
			return openSurfaceFile(pkg, item.Dir+"/"+name)
		}
	}
	return walkStaticWebFiles(label, site, open)
}

// Check the opened descriptor against the pinned package directory before
// reading it. The Web Bundle opener rejects links along the file path.
func openSurfaceFile(pkg *os.Root, rel string) (*os.File, error) {
	expected, err := pkg.Lstat(filepath.FromSlash(rel))
	if err != nil {
		return nil, err
	}
	file, err := openUnlinkedPackageFile(pkg.Name(), rel)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(expected, info) || !singlePackageLink(file, info) {
		_ = file.Close()
		return nil, fmt.Errorf("expected an unchanged regular file without links")
	}
	return file, nil
}
