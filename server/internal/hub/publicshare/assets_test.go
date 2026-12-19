package publicshare

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func assertWellFormedSingleRootSVG(t *testing.T, raw []byte) {
	t.Helper()
	dec := xml.NewDecoder(bytes.NewReader(raw))
	roots := 0
	depth := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("output is not valid XML: %v\nsvg=%s", err, string(raw))
		}
		switch el := tok.(type) {
		case xml.StartElement:
			if depth == 0 {
				roots++
				if el.Name.Local != "svg" || el.Name.Space != "http://www.w3.org/2000/svg" {
					t.Fatalf("unexpected root element %+v\nsvg=%s", el.Name, string(raw))
				}
			} else if el.Name.Space != "http://www.w3.org/2000/svg" {
				t.Fatalf("element %+v escaped SVG namespace\nsvg=%s", el.Name, string(raw))
			}
			seen := make(map[string]bool, len(el.Attr))
			for _, a := range el.Attr {
				key := a.Name.Space + "\x00" + a.Name.Local
				if seen[key] {
					t.Fatalf("duplicate XML attribute %q on <%s>\nsvg=%s", a.Name.Local, el.Name.Local, string(raw))
				}
				seen[key] = true
			}
			depth++
		case xml.EndElement:
			depth--
		}
	}
	if roots != 1 {
		t.Fatalf("expected 1 root element, got %d\nsvg=%s", roots, string(raw))
	}
}

func TestSanitizeSVGBytesSecurityAndWellFormedness(t *testing.T) {
	t.Run("standard svg emits single xmlns and is idempotent across re-sanitization", func(t *testing.T) {
		in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10" fill="url(#grad1) #000" clip-path="url('#clip1')"/></svg>`)
		pass1, err := sanitizeSVGBytes(in)
		if err != nil {
			t.Fatalf("pass1 sanitizeSVGBytes failed: %v", err)
		}
		assertWellFormedSingleRootSVG(t, pass1)
		if strings.Count(string(pass1), `xmlns="http://www.w3.org/2000/svg"`) != 1 {
			t.Fatalf("expected exactly one xmlns declaration, got: %s", string(pass1))
		}
		if !strings.Contains(string(pass1), `fill="url(#grad1) #000"`) || !strings.Contains(string(pass1), `clip-path="url(&#39;#clip1&#39;)"`) {
			t.Fatalf("safe local url(#...) attributes should be preserved, got: %s", string(pass1))
		}
		pass2, err := sanitizeSVGBytes(pass1)
		if err != nil {
			t.Fatalf("pass2 sanitizeSVGBytes failed: %v", err)
		}
		assertWellFormedSingleRootSVG(t, pass2)
		if !bytes.Equal(pass1, pass2) {
			t.Fatalf("sanitizeSVGBytes is not idempotent:\npass1=%s\npass2=%s", string(pass1), string(pass2))
		}
	})

	t.Run("strips mixed local and external url() values and CSS escapes", func(t *testing.T) {
		in := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect fill="url(#safe) url(https://evil.example/leak)" stroke="url(https://evil.example/s) url(#ok)" clip-path="url(#a) url(//evil.example/x)" mask="\75rl(https://evil.example/m)" marker-end="url(https://evil.example/unclosed"/><circle fill="java&#x09;script:alert(1)" cx="5" cy="5" r="2"/></svg>`)
		out, err := sanitizeSVGBytes(in)
		if err != nil {
			t.Fatalf("sanitizeSVGBytes failed: %v", err)
		}
		assertWellFormedSingleRootSVG(t, out)
		lower := strings.ToLower(string(out))
		for _, bad := range []string{"evil.example", "75rl", "javascript", "script:"} {
			if strings.Contains(lower, bad) {
				t.Fatalf("sanitized SVG retained forbidden payload %q: %s", bad, string(out))
			}
		}
	})

	t.Run("rejects foreign root namespace and strips foreign child namespaces and attributes", func(t *testing.T) {
		if _, err := sanitizeSVGBytes([]byte(`<svg xmlns="http://www.w3.org/1999/xhtml"><rect/></svg>`)); err == nil {
			t.Fatal("expected non-SVG root namespace to be rejected")
		}
		in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:id="http://www.w3.org/1999/xhtml"><g xmlns="http://www.w3.org/1999/xhtml"><title>foreign-title</title></g><rect id="keep" id="dup" id:id="foreign-attr" width="5" height="5"/></svg>`)
		out, err := sanitizeSVGBytes(in)
		if err != nil {
			t.Fatalf("sanitizeSVGBytes failed: %v", err)
		}
		assertWellFormedSingleRootSVG(t, out)
		s := string(out)
		for _, bad := range []string{"foreign-title", "foreign-attr", "1999/xhtml", "xmlns:id"} {
			if strings.Contains(s, bad) {
				t.Fatalf("sanitized SVG retained foreign namespace artifact %q: %s", bad, s)
			}
		}
		if !strings.Contains(s, `id="keep"`) {
			t.Fatalf("expected valid id attribute to be kept, got: %s", s)
		}
	})

	t.Run("preserves local xlink:href with valid namespace and strips external xlink:href", func(t *testing.T) {
		in := []byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink"><use xlink:href="#icon"/><use xlink:href="https://evil.example/x.svg#y"/></svg>`)
		pass1, err := sanitizeSVGBytes(in)
		if err != nil {
			t.Fatalf("sanitizeSVGBytes failed: %v", err)
		}
		assertWellFormedSingleRootSVG(t, pass1)
		s := string(pass1)
		if strings.Contains(s, "evil.example") {
			t.Fatalf("external xlink:href survived sanitization: %s", s)
		}
		if !strings.Contains(s, `xlink:href="#icon"`) || !strings.Contains(s, `xmlns:xlink="http://www.w3.org/1999/xlink"`) {
			t.Fatalf("valid local xlink:href and namespace should be preserved, got: %s", s)
		}
		pass2, err := sanitizeSVGBytes(pass1)
		if err != nil {
			t.Fatalf("pass2 failed: %v", err)
		}
		assertWellFormedSingleRootSVG(t, pass2)
		if !bytes.Equal(pass1, pass2) {
			t.Fatalf("xlink SVG sanitization not idempotent:\npass1=%s\npass2=%s", string(pass1), string(pass2))
		}
	})

	t.Run("rejects multiple root svg elements", func(t *testing.T) {
		if _, err := sanitizeSVGBytes([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect/></svg><svg xmlns="http://www.w3.org/2000/svg"><circle/></svg>`)); err == nil {
			t.Fatal("expected multiple root <svg> elements to be rejected")
		}
	})

	t.Run("handles Unicode case-folding byte length changes in url() without panic or bypass", func(t *testing.T) {
		// Under Go's strings.ToLower:
		// - U+023A ('Ⱥ', 2 UTF-8 bytes) expands to U+2C65 ('ⱥ', 3 UTF-8 bytes), causing
		//   val[start : start+endRel] to panic out-of-bounds or shift forward onto trailing #fragment text.
		// - U+0130 ('İ', 2 UTF-8 bytes) shrinks to 'i' (1 UTF-8 byte), causing val[start : start+endRel]
		//   to mis-slice valid local fragments or shift backward onto preceding #fragment text.
		localIn := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect fill="ȺȺurl(#Grad)" stroke="İİurl(#Stroke)" clip-path="/*Ⱥİ*/URL(&#39;#Clip&#39;)"/></svg>`)
		out, err := sanitizeSVGBytes(localIn)
		if err != nil {
			t.Fatalf("sanitizeSVGBytes failed on valid Unicode + local url(): %v", err)
		}
		assertWellFormedSingleRootSVG(t, out)
		for _, want := range []string{
			`fill="ȺȺurl(#Grad)"`,
			`stroke="İİurl(#Stroke)"`,
			`clip-path="/*Ⱥİ*/URL(&#39;#Clip&#39;)"`,
		} {
			if !strings.Contains(string(out), want) {
				t.Fatalf("expected valid local fragment attribute %s to be preserved, got: %s", want, string(out))
			}
		}

		// Expanding prefix shifts start forward onto trailing #fragment text.
		forwardBypass := fmt.Sprintf("/*%s*/url(https://evil.example/x)/*#%s*/", strings.Repeat("Ⱥ", 25), strings.Repeat("a", 25))
		if allSVGURLsAreLocalFragments(forwardBypass) {
			t.Fatalf("allSVGURLsAreLocalFragments bypassed by expanding Unicode case-fold on %q", forwardBypass)
		}
		// Shrinking prefix shifts start backward onto preceding #fragment text.
		backwardBypass := fmt.Sprintf("/*%s#%s*/url(https://evil.example/x)", strings.Repeat("İ", 28), strings.Repeat("a", 21))
		if allSVGURLsAreLocalFragments(backwardBypass) {
			t.Fatalf("allSVGURLsAreLocalFragments bypassed by shrinking Unicode case-fold on %q", backwardBypass)
		}

		bypassIn := []byte(fmt.Sprintf(
			`<svg xmlns="http://www.w3.org/2000/svg"><rect fill=%q stroke=%q clip-path="ȺȺurl(#ok) url(https://evil.example/second)"/></svg>`,
			forwardBypass, backwardBypass,
		))
		bypassOut, err := sanitizeSVGBytes(bypassIn)
		if err != nil {
			t.Fatalf("sanitizeSVGBytes failed on Unicode bypass payload: %v", err)
		}
		assertWellFormedSingleRootSVG(t, bypassOut)
		if strings.Contains(strings.ToLower(string(bypassOut)), "evil.example") {
			t.Fatalf("external url() survived Unicode case-folding sanitization: %s", string(bypassOut))
		}
	})
}
