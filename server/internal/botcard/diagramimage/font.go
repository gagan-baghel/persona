package diagramimage

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
)

// fontEnvVars lets operators pin a CJK font without code changes (e.g. in the
// slim deployment image that lacks the host's Noto font). The PERSONA_* prefix
// follows the repository-wide env naming convention; the legacy
// DIAGRAMIMAGE_FONT_PATH name is still honored as a fallback.
var fontEnvVars = []string{"PERSONA_DIAGRAM_FONT_PATH", "DIAGRAMIMAGE_FONT_PATH"}

// fontFileGlobs are basename fragments matched case-insensitively inside the
// standard font directories. CJK coverage is the goal: Noto Sans CJK / Source
// Han Sans / WenQuanYi / Droid Sans Fallback all cover common Han ideographs.
var fontFileGlobs = []string{
	"NotoSansCJK",
	"NotoSerifCJK",
	"SourceHanSans",
	"SourceHanSerif",
	"wqy",
	"DroidSansFallback",
	"uming",
	"ukai",
	"arphic",
}

// wellKnownFonts are tried verbatim before filesystem globbing.
var wellKnownFonts = []string{
	"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/opentype/noto/NotoSansCJKsc-Regular.otf",
	"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
	"/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc",
	"/usr/share/fonts/truetype/wqy/wqy-microhei.ttc",
	"/usr/share/fonts/truetype/arphic/uming.ttc",
	"/usr/share/fonts/truetype/arphic/ukai.ttc",
}

// maxFontScanDepth bounds findInDir recursion: the top directory is depth 0
// and descent stops after this many subdirectory levels (2 covers the common
// fonts/<vendor>/<family>/ layout).
const maxFontScanDepth = 2

// fontSearchDirs are scanned (bounded recursion) for CJK font files.
var fontSearchDirs = []string{
	"/usr/share/fonts",
	"/usr/local/share/fonts",
	"/opt/share/fonts",
}

// FindFont returns the first readable TTF/OTF/TTC font that plausibly covers
// CJK text, or "" when none exists. It honors PERSONA_DIAGRAM_FONT_PATH (and
// the legacy DIAGRAMIMAGE_FONT_PATH) and the per-user font directory. The
// returned path is a best-effort discovery; callers should still tolerate load
// failure (RenderPNG degrades to shapes-only).
func FindFont() string {
	for _, env := range fontEnvVars {
		if p := strings.TrimSpace(os.Getenv(env)); p != "" && readableFont(p) {
			return p
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		userDir := filepath.Join(home, ".local", "share", "fonts")
		if p := findInDir(userDir); p != "" {
			return p
		}
	}
	for _, p := range wellKnownFonts {
		if readableFont(p) {
			return p
		}
	}
	for _, dir := range fontSearchDirs {
		if p := findInDir(dir); p != "" {
			return p
		}
	}
	return ""
}

// findInDir looks for a CJK font in dir and a bounded number of subdirectory
// levels (see maxFontScanDepth).
func findInDir(dir string) string {
	return findInDirDepth(dir, 0)
}

// findInDirDepth scans dir; depth 0 is the top directory and recursion is
// limited to maxFontScanDepth levels so a deep/unusual font tree cannot make
// discovery unbounded.
func findInDirDepth(dir string, depth int) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	// Prefer SC/Regular named files over generic matches for determinism.
	var fallback string
	for _, e := range entries {
		if e.IsDir() {
			if depth >= maxFontScanDepth {
				continue
			}
			if p := findInDirDepth(filepath.Join(dir, e.Name()), depth+1); p != "" {
				return p
			}
			continue
		}
		name := e.Name()
		if !isFontFile(name) {
			continue
		}
		lower := strings.ToLower(name)
		if !matchesCJK(lower) {
			continue
		}
		p := filepath.Join(dir, name)
		if !readableFont(p) {
			continue
		}
		if strings.Contains(lower, "sc") || strings.Contains(lower, "regular") {
			return p
		}
		if fallback == "" {
			fallback = p
		}
	}
	return fallback
}

func isFontFile(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".ttf") ||
		strings.HasSuffix(lower, ".otf") ||
		strings.HasSuffix(lower, ".ttc")
}

func matchesCJK(lowerName string) bool {
	for _, g := range fontFileGlobs {
		if strings.Contains(lowerName, strings.ToLower(g)) {
			return true
		}
	}
	return false
}

func readableFont(p string) bool {
	if p == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// loadFace parses path and builds a face at sizePx (DPI 72 so one font unit
// maps to one pixel). TTC collections use the first font; Noto/WenQuanYi
// collections order a CJK-capable face first. A missing path or parse error
// yields ok=false so the caller can degrade.
func loadFace(path string, sizePx float64) (font.Face, bool) {
	if path == "" || sizePx <= 0 {
		return nil, false
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return nil, false
	}
	var f *opentype.Font
	lower := strings.ToLower(path)
	if strings.HasSuffix(lower, ".ttc") {
		col, err := opentype.ParseCollection(data)
		if err != nil || col.NumFonts() == 0 {
			return nil, false
		}
		f, err = col.Font(0)
		if err != nil {
			return nil, false
		}
	} else {
		f, err = opentype.Parse(data)
		if err != nil {
			return nil, false
		}
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: sizePx, DPI: 72, Hinting: font.HintingFull})
	if err != nil {
		return nil, false
	}
	return face, true
}
