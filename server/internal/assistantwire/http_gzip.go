package assistantwire

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strings"
	"sync"
)

const minGzipBody = 8 << 10

var httpGzipWriters = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(io.Discard, 6)
	return w
}}

// WithBodyGzip encodes a complete reply when the hub opted in and the encoded body is smaller.
func (r HTTPResponse) WithBodyGzip(accept bool) HTTPResponse {
	if !accept || len(r.Body) < minGzipBody || r.Status < http.StatusOK || r.Status >= http.StatusMultipleChoices {
		return r
	}
	h := r.CanonicalHeader()
	switch {
	case r.Status == http.StatusNoContent, r.Status == http.StatusResetContent, r.Status == http.StatusPartialContent,
		len(h.Values("Content-Encoding")) != 0, h.Get("Content-Range") != "", len(h.Values("Set-Cookie")) != 0,
		h.Get("Content-Digest") != "", h.Get("Repr-Digest") != "", h.Get("Content-MD5") != "":
		return r
	}

	var compressed bytes.Buffer
	w := httpGzipWriters.Get().(*gzip.Writer)
	w.Reset(&compressed)
	_, writeErr := w.Write(r.Body)
	closeErr := w.Close()
	w.Reset(io.Discard)
	httpGzipWriters.Put(w)
	if writeErr != nil || closeErr != nil || compressed.Len() >= len(r.Body) {
		return r
	}

	if h.Get("Content-Type") == "" {
		h.Set("Content-Type", http.DetectContentType(r.Body))
	}
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
	// A strong validator names the identity bytes. Keep its opaque value for weak If-None-Match comparison.
	if tag := h.Get("ETag"); tag != "" && !strings.HasPrefix(tag, "W/") {
		h.Set("ETag", "W/"+tag)
	}
	addEncodingVary(h)
	r.Header, r.Body = h, compressed.Bytes()
	return r
}

func addEncodingVary(h http.Header) {
	for _, value := range h.Values("Vary") {
		for token := range strings.SplitSeq(value, ",") {
			token = strings.TrimSpace(token)
			if token == "*" || strings.EqualFold(token, "Accept-Encoding") {
				return
			}
		}
	}
	h.Add("Vary", "Accept-Encoding")
}
