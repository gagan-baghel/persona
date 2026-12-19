package textfmt

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
	"golang.org/x/net/html"
)

type strikethroughFixture struct {
	Version int `json:"version"`
	Cases   []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Source      string `json:"source"`
		Input       struct {
			Markdown string `json:"markdown"`
		} `json:"input"`
		Expected struct {
			Struck []string `json:"struck"`
			Text   string   `json:"text"`
		} `json:"expected"`
	} `json:"cases"`
}

func TestSharedMarkdownStrikethroughFixtures(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "markdown", "strikethrough.json"))
	if err != nil {
		t.Fatalf("read strikethrough.json: %v", err)
	}
	var fixture strikethroughFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("unmarshal strikethrough.json: %v", err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("strikethrough.json has no cases")
	}

	md := goldmark.New(goldmark.WithExtensions(GFM()))
	for _, tc := range fixture.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var buf bytes.Buffer
			if err := md.Convert([]byte(tc.Input.Markdown), &buf); err != nil {
				t.Fatalf("convert: %v", err)
			}
			doc, err := html.Parse(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("parse html: %v", err)
			}
			struck, text, linkHref := collectDelAndText(doc)
			if !slices.Equal(struck, tc.Expected.Struck) {
				t.Fatalf("struck = %q, want %q (html: %s)", struck, tc.Expected.Struck, buf.String())
			}
			if text != tc.Expected.Text {
				t.Fatalf("text = %q, want %q (html: %s)", text, tc.Expected.Text, buf.String())
			}
			if tc.Name == "tilde_in_link_label_and_url" && linkHref != "https://example.com/~user/a~b" {
				t.Fatalf("href = %q, want https://example.com/~user/a~b", linkHref)
			}
		})
	}
}

func TestPlainMarkdownPreservesSingleTildeRanges(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Remaining ~14~16 ms gap", "Remaining ~14~16 ms gap"},
		{"Patch A (-15~18 ms) + Patch B (-5~7 ms)", "Patch A (-15~18 ms) + Patch B (-5~7 ms)"},
		{"This is ~~removed~~ text", "This is removed text"},
		{"From ~10~20 ms to ~~30 ms~~ now", "From ~10~20 ms to 30 ms now"},
	} {
		if got := PlainMarkdown(tc.in); got != tc.want {
			t.Errorf("PlainMarkdown(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func collectDelAndText(root *html.Node) (struck []string, text, firstHref string) {
	var all strings.Builder
	var walk func(n *html.Node, delBuf *strings.Builder)
	walk = func(n *html.Node, delBuf *strings.Builder) {
		switch n.Type {
		case html.TextNode:
			all.WriteString(n.Data)
			if delBuf != nil {
				delBuf.WriteString(n.Data)
			}
		case html.ElementNode:
			if n.Data == "a" && firstHref == "" {
				for _, a := range n.Attr {
					if a.Key == "href" {
						firstHref = a.Val
						break
					}
				}
			}
			if n.Data == "del" {
				var cur strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c, &cur)
				}
				struck = append(struck, cur.String())
				if delBuf != nil {
					delBuf.WriteString(cur.String())
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, delBuf)
		}
	}
	walk(root, nil)
	return struck, strings.TrimSpace(all.String()), firstHref
}
