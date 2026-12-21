package artifactrules

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/pageruntime"
)

func TestInjectHeadScriptTable(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"head":            {`<!doctype html><html><head><title>x</title></head><body></body></html>`, `<!doctype html><html><head>S<title>x</title></head><body></body></html>`},
		"head attributes": {"<!DOCTYPE html>\n<HTML lang=en>\n<HEAD data-x='1'>\n<meta charset=utf-8>", "<!DOCTYPE html>\n<HTML lang=en>\n<HEAD data-x='1'>S\n<meta charset=utf-8>"},
		"comment head":    {`<!-- <head> --><html><head></head></html>`, `<!-- <head> --><html><head>S</head></html>`},
		"no head":         {`<!doctype html><html><body><p>x</p></body></html>`, `<!doctype html><html>S<body><p>x</p></body></html>`},
		"fragment":        {`  <div>x</div>`, `  S<div>x</div>`},
		"text first":      {`hello <b>x</b>`, `Shello <b>x</b>`},
		"script first":    {`<script>a()</script><head></head>`, `S<script>a()</script><head></head>`},
		"bom":             {"\ufeff<html><head></head></html>", "\ufeff<html><head>S</head></html>"},
		"empty":           {``, `S`},
		"comment only":    {`<!-- x -->`, `<!-- x -->S`},
	} {
		if got := string(InjectHeadScript([]byte(tc.in), []byte("S"))); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

func TestHeadInsertAt(t *testing.T) {
	doc := []byte(`<html><head><title>t</title></head></html>`)
	at := HeadInsertAt(doc)
	if string(doc[:at]) != `<html><head>` {
		t.Fatalf("insert offset = %d, prefix %q", at, doc[:at])
	}
}

func TestInjectRuntimeUsesPageRuntime(t *testing.T) {
	got := string(InjectRuntime([]byte(`<html><head></head></html>`), "ns123", "/s/tok/", false))
	want := pageruntime.InlineScript("ns123", "/s/tok/", false)
	if !strings.HasPrefix(got, `<html><head>`+want) {
		t.Fatalf("runtime not inserted right after head: %.200q", got)
	}
	preview := string(InjectRuntime([]byte(`<html></html>`), "pns", "/p/ptok/", true))
	if !strings.Contains(preview, pageruntime.InlineScript("pns", "/p/ptok/", true)) {
		t.Fatalf("preview runtime missing: %.200q", preview)
	}
}
