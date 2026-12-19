package extension

import (
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"io"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/lazyre"
)

type sealedWebFile struct {
	body, media string
}

func sealedWebMediaType(name, data string) string {
	ext := strings.ToLower(path.Ext(name))
	media := http.DetectContentType([]byte(data[:min(len(data), 512)]))
	switch ext {
	case ".html", ".htm", ".js", ".mjs", ".css":
		if !utf8.ValidString(data) || strings.ContainsRune(data, 0) || strings.HasPrefix(data, "\x7fELF") {
			return ""
		}
		if (ext == ".html" || ext == ".htm") && (strings.HasPrefix(media, "text/plain;") || strings.HasPrefix(media, "text/html;")) {
			return "text/html"
		}
		if strings.HasPrefix(media, "text/plain;") {
			if ext == ".css" {
				return "text/css"
			}
			return "text/javascript"
		}
	case ".json":
		if utf8.ValidString(data) && json.Valid([]byte(data)) {
			return "application/json"
		}
	case ".svg":
		if staticWebSVG(data) {
			return "image/svg+xml"
		}
	case ".avif":
		if len(data) < 16 || data[4:8] != "ftyp" {
			return ""
		}
		size := int(binary.BigEndian.Uint32([]byte(data[:4])))
		if size < 16 || size > len(data) || size%4 != 0 {
			return ""
		}
		for offset := 8; offset < size; offset += 4 {
			if offset != 12 && (data[offset:offset+4] == "avif" || data[offset:offset+4] == "avis") {
				return "image/avif"
			}
		}
	default:
		switch media {
		case "image/png", "image/jpeg", "image/webp", "image/gif", "font/woff2", "font/woff":
			_, subtype, _ := strings.Cut(media, "/")
			if ext == "."+subtype || ext == ".jpg" && subtype == "jpeg" {
				return media
			}
		}
	}
	return ""
}

var svgFragmentURL = lazyre.New(`(?i)url\(\s*['"]?#[\w.-]+['"]?\s*\)`)

func staticWebSVG(data string) bool {
	decoder := xml.NewDecoder(strings.NewReader(strings.TrimPrefix(data, "\ufeff")))
	depth, root := 0, false
	for {
		token, err := decoder.Token()
		if err != nil {
			return err == io.EOF && root && depth == 0
		}
		switch element := token.(type) {
		case xml.StartElement:
			if depth == 0 && (root || element.Name.Local != "svg") || element.Name.Space != "" && element.Name.Space != "http://www.w3.org/2000/svg" {
				return false
			}
			root = true
			depth++
			switch strings.ToLower(element.Name.Local) {
			case "svg", "g", "defs", "use", "symbol", "title", "desc", "path", "rect", "circle", "ellipse", "line", "polyline", "polygon",
				"text", "tspan", "lineargradient", "radialgradient", "stop", "clippath", "mask", "pattern", "marker":
			default:
				return false
			}
			for _, attr := range element.Attr {
				key := strings.ToLower(attr.Name.Local)
				value := strings.ToLower(strings.TrimSpace(attr.Value))
				if strings.HasPrefix(key, "on") || key == "base" || key == "src" || key == "href" && !strings.HasPrefix(value, "#") ||
					strings.ContainsAny(value, `\@`) || strings.Contains(value, "/*") || strings.Contains(value, "javascript:") ||
					strings.Contains(svgFragmentURL.ReplaceAllString(value, ""), "url(") {
					return false
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(element)) != "" {
				return false
			}
		case xml.Directive:
			return false
		case xml.ProcInst:
			if element.Target != "xml" || root {
				return false
			}
		}
	}
}
