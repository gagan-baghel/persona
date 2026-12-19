package extension

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func logoPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	return encodeIconPNG(t, image.NewNRGBA(image.Rect(0, 0, width, height)))
}

func encodeIconPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestBundledIconPNGChecks(t *testing.T) {
	good := logoPNG(t, 512, 512)
	if err := CheckIcon(good); err != nil {
		t.Fatal(err)
	}
	oversizedDimensions := bytes.Clone(good)
	binary.BigEndian.PutUint32(oversizedDimensions[16:20], 8192)
	binary.BigEndian.PutUint32(oversizedDimensions[20:24], 8192)
	binary.BigEndian.PutUint32(oversizedDimensions[29:33], crc32.ChecksumIEEE(oversizedDimensions[12:29]))
	for name, data := range map[string][]byte{
		"missing":          nil,
		"svg":              []byte(`<svg viewBox="0 0 512 512"/>`),
		"small":            logoPNG(t, 128, 128),
		"not-square":       logoPNG(t, 512, 256),
		"truncated":        good[:len(good)-20],
		"large-file":       append(bytes.Clone(good), make([]byte, IconMost)...),
		"large-dimensions": oversizedDimensions,
	} {
		t.Run(name, func(t *testing.T) {
			if CheckIcon(data) == nil {
				t.Fatal("invalid artwork accepted")
			}
		})
	}
}

func TestBundledIconLocalFileBounds(t *testing.T) {
	root := t.TempDir()
	assets := filepath.Join(root, "assets")
	if err := os.Mkdir(assets, 0o700); err != nil {
		t.Fatal(err)
	}
	good := logoPNG(t, 512, 512)
	file := filepath.Join(root, IconPath)
	if err := os.WriteFile(file, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := ReadIcon(root); err != nil || !bytes.Equal(data, good) || !HasIcon(root) {
		t.Fatal("local icon unavailable", err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.png")
	if err := os.WriteFile(outside, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, file); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIcon(root); err == nil || HasIcon(root) {
		t.Fatal("file symlink accepted")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(assets); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), assets); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadIcon(root); err == nil || HasIcon(root) {
		t.Fatal("directory symlink accepted")
	}
	if _, err := ReadIcon(""); err == nil {
		t.Fatal("empty root accepted")
	}
}

func navIconPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	img.SetNRGBA(width/2, height/2, color.NRGBA{A: 0xff})
	return encodeIconPNG(t, img)
}

func TestNavIconPNGChecks(t *testing.T) {
	mask := navIconPNG(t, 32, 32)
	translucent := image.NewNRGBA64(image.Rect(0, 0, 32, 32))
	translucent.SetNRGBA64(0, 0, color.NRGBA64{A: 1})
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"minimum dimensions", mask, true},
		{"maximum dimensions", navIconPNG(t, 1024, 1024), true},
		{"translucent 16-bit pixel", encodeIconPNG(t, translucent), true},
		{"empty", nil, false},
		{"non-PNG", []byte("not a PNG"), false},
		{"truncated", mask[:len(mask)-12], false},
		{"fully opaque", encodeIconPNG(t, image.NewGray(image.Rect(0, 0, 32, 32))), false},
		{"fully transparent", logoPNG(t, 32, 32), false},
		{"too small", navIconPNG(t, 31, 31), false},
		{"too wide", navIconPNG(t, 1025, 1025), false},
		{"non-square", navIconPNG(t, 32, 48), false},
		{"over 256 KiB", append(bytes.Clone(mask), make([]byte, (256<<10)+1-len(mask))...), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := CheckNavIcon(tc.data); (err == nil) != tc.valid {
				t.Errorf("CheckNavIcon() error = %v, want valid = %v", err, tc.valid)
			}
		})
	}
}

func TestNavIconLocalFile(t *testing.T) {
	root := t.TempDir()
	assets := filepath.Join(root, "assets")
	if err := os.Mkdir(assets, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(assets, "nav-icon.png")
	if HasNavIcon(root) {
		t.Fatal("advertised a missing navigation icon")
	}
	mask := navIconPNG(t, 128, 128)
	if err := os.WriteFile(file, mask, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadNavIcon(root); err != nil || !bytes.Equal(got, mask) || !HasNavIcon(root) {
		t.Fatalf("valid navigation icon unavailable: %v", err)
	}
	if err := os.WriteFile(file, logoPNG(t, 128, 128), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadNavIcon(root); err == nil || HasNavIcon(root) {
		t.Fatal("accepted an invalid navigation icon")
	}
	if _, err := ReadNavIcon(""); err == nil {
		t.Fatal("accepted an empty extension root")
	}
}

func TestNavIconPathAndSymlinks(t *testing.T) {
	if !ValidNavIconPath("assets/nav-icon.png") {
		t.Fatal("rejected the canonical navigation icon path")
	}
	for _, path := range []string{IconPath, "../assets/nav-icon.png", "assets/../assets/nav-icon.png", "/assets/nav-icon.png"} {
		if ValidNavIconPath(path) {
			t.Errorf("accepted noncanonical navigation icon path %q", path)
		}
	}

	parent := t.TempDir()
	root := filepath.Join(parent, "extension")
	assets := filepath.Join(root, "assets")
	outside := filepath.Join(parent, "outside")
	mask := navIconPNG(t, 32, 32)
	for _, dir := range []string{assets, outside} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.png"), mask, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(root, NavIconPath)
	for _, target := range []string{"other.png", "../../outside/other.png"} {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadNavIcon(root); err == nil || HasNavIcon(root) {
			t.Errorf("accepted a file symlink to %q", target)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	realAssets := filepath.Join(root, "real-assets")
	if err := os.Rename(assets, realAssets); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realAssets, "nav-icon.png"), mask, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real-assets", assets); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadNavIcon(root); err == nil || HasNavIcon(root) {
		t.Fatal("accepted a directory symlink")
	}
}

func iconArchive(t *testing.T, headers []*tar.Header, data []byte) string {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg && h.Size == int64(len(data)) {
			if _, err := tw.Write(data); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	file := filepath.Join(t.TempDir(), "package.tgz")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestBundledIconArchiveChecks(t *testing.T) {
	data := logoPNG(t, 512, 512)
	h := func(name string) *tar.Header {
		return &tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg, Size: int64(len(data))}
	}
	for _, path := range []string{IconPath, "example/" + IconPath} {
		file := iconArchive(t, []*tar.Header{h(path)}, data)
		if got, err := PackageIcon(file, "archive.tgz", "example"); err != nil || !bytes.Equal(got, data) {
			t.Fatal("valid archive", path, err)
		}
	}
	for name, headers := range map[string][]*tar.Header{
		"traversal":       {h("../" + IconPath)},
		"absolute":        {h("/" + IconPath)},
		"duplicate":       {h(IconPath), h(IconPath)},
		"other-extension": {h("other/" + IconPath)},
		"symlink":         {{Name: IconPath, Typeflag: tar.TypeSymlink, Linkname: "other.png"}},
		"directory-link":  {{Name: "assets", Typeflag: tar.TypeSymlink, Linkname: "other"}, h(IconPath)},
		"hard-link":       {{Name: IconPath, Typeflag: tar.TypeLink, Linkname: "other.png"}},
		"missing":         {h("other.png")},
		"large-header":    {{Name: IconPath, Mode: 0o644, Typeflag: tar.TypeReg, Size: IconMost + 1}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := PackageIcon(iconArchive(t, headers, data), "archive.tar.gz", "example"); err == nil {
				t.Fatal("unsafe archive accepted")
			}
		})
	}
	var b bytes.Buffer
	zw := zip.NewWriter(&b)
	w, err := zw.Create("example/" + IconPath)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(data)
	_ = zw.Close()
	file := filepath.Join(t.TempDir(), "package.zip")
	if err := os.WriteFile(file, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := PackageIcon(file, "package.zip", "example"); err != nil || !bytes.Equal(got, data) {
		t.Fatal("zip", err)
	}
	for _, field := range []int{8, 10} {
		bad := bytes.Clone(b.Bytes())
		eocd := bytes.LastIndex(bad, []byte{'P', 'K', 5, 6})
		binary.LittleEndian.PutUint16(bad[eocd+field:eocd+field+2], 65535)
		if err := os.WriteFile(file, bad, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := PackageIcon(file, "package.zip", "example"); err == nil {
			t.Fatal("unbounded ZIP directory accepted")
		}
	}
}

func TestBundledIconSourceAndCatalogProjection(t *testing.T) {
	var fields map[string]any
	if err := json.Unmarshal([]byte(exampleManifest), &fields); err != nil {
		t.Fatal(err)
	}
	fields["icon"] = IconPath
	data, _ := json.Marshal(fields)
	m, err := Parse(data)
	if err != nil || m.Icon != IconPath {
		t.Fatal("source icon", err)
	}
	packed, err := PackagedManifest(data, false)
	if err != nil {
		t.Fatal(err)
	}
	var projected map[string]any
	_ = json.Unmarshal(packed, &projected)
	if _, ok := projected["icon"]; ok {
		t.Fatal("source-only icon leaked into runtime manifest")
	}
	for _, path := range []string{IconPath, "../secret.png", "https://example.com/logo.png", "assets/other.svg"} {
		payload := popularityPayload(t, "extensions", map[string]any{"icon": path}, "")
		ix, _, err := ParseIndex(payload)
		if err != nil || len(ix.Extensions) != 1 {
			t.Fatal(err)
		}
		if got := ix.Extensions[0].Icon; (path == IconPath && got != IconPath) || (path != IconPath && got != "") {
			t.Fatal("catalog icon path", path, got)
		}
	}
}
