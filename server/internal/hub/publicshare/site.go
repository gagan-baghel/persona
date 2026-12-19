package publicshare

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/publicpage"
)

const (
	PagePrefix   = "/r/"
	assetsPrefix = "/review-assets/"
)

func IsPath(p string) bool {
	return p == "/r" || strings.HasPrefix(p, PagePrefix) ||
		strings.HasPrefix(p, assetsPrefix) ||
		strings.HasPrefix(p, "/public-review/") ||
		strings.HasPrefix(p, Prefix)
}

func exactPageToken(p, rawPath string) (string, bool) {
	if rawPath != "" {
		return "", false
	}
	rest, ok := strings.CutPrefix(p, PagePrefix)
	if !ok || !ValidToken(rest) {
		return "", false
	}
	return rest, true
}

func RedactPath(p string) string {
	if strings.HasPrefix(p, PagePrefix) {
		return PagePrefix + "<capability>"
	}
	if rest, ok := strings.CutPrefix(p, Prefix); ok {
		tok, tail, hasTail := strings.Cut(rest, "/")
		if tok == "" {
			return Prefix
		}
		if hasTail {
			if strings.HasPrefix(tail, "assets/") {
				return Prefix + "<capability>/assets/<asset>"
			}
			return Prefix + "<capability>/" + tail
		}
		return Prefix + "<capability>"
	}
	return p
}

func notFoundPage(w http.ResponseWriter, r *http.Request, dedicated func() bool) {
	if publicpage.WantsJSON(r, false) {
		NotFound(w)
		return
	}
	if dedicated() {
		publicpage.WriteUnavailableHTML(w, r, http.StatusNotFound)
		return
	}
	publicpage.WriteAppOriginUnavailableHTML(w, r, http.StatusNotFound)
}

func ServeSite(w http.ResponseWriter, r *http.Request, dir string, webDist fs.FS, dedicated func() bool) {
	Headers(w)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		NotFound(w)
		return
	}
	name := ""
	if _, ok := exactPageToken(r.URL.Path, r.URL.RawPath); ok {
		name = "index.html"
	} else if strings.HasPrefix(r.URL.Path, assetsPrefix) && r.URL.RawPath == "" && path.Clean(r.URL.Path) == r.URL.Path {
		name = strings.TrimPrefix(r.URL.Path, "/")
	}
	if name == "" || strings.Contains(name, "..") {
		notFoundPage(w, r, dedicated)
		return
	}
	var site fs.FS
	if dir != "" {
		dir := filepath.Join(dir, "web", "public-review")
		if st, err := os.Stat(filepath.Join(dir, "index.html")); err == nil && st.Mode().IsRegular() {
			site = os.DirFS(dir)
		}
	}
	if site == nil {
		embedded, err := fs.Sub(webDist, "webdist/public-review")
		if err == nil {
			if st, err := fs.Stat(embedded, "index.html"); err == nil && st.Mode().IsRegular() {
				site = embedded
			}
		}
	}
	if site == nil {
		notFoundPage(w, r, dedicated)
		return
	}
	f, err := site.Open(name)
	if err != nil {
		notFoundPage(w, r, dedicated)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
		notFoundPage(w, r, dedicated)
		return
	}
	b, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(b) > 2<<20 {
		notFoundPage(w, r, dedicated)
		return
	}
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write(b)
	}
}
