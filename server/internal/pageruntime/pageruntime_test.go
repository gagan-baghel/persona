package pageruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/i18n"
)

func TestNamespaceDeterministicAndDomainSeparated(t *testing.T) {
	id := "art_01JTESTARTIFACT"
	sum := sha256.Sum256([]byte("persona-page:" + id))
	want := hex.EncodeToString(sum[:])[:12]

	got := Namespace(id)
	if got != want {
		t.Fatalf("Namespace(%q) = %q, want %q", id, got, want)
	}
	if len(got) != 12 {
		t.Fatalf("len(Namespace) = %d, want 12", len(got))
	}
	if got == Namespace("art_01JOTHER") {
		t.Fatal("distinct artifact IDs produced identical namespaces")
	}
	prev := PreviewNamespace(id)
	if len(prev) != 12 {
		t.Fatalf("len(PreviewNamespace) = %d, want 12", len(prev))
	}
	if prev == got {
		t.Fatal("PreviewNamespace must be domain-separated from Namespace")
	}
}

func TestEmbeddedRuntimeIntegrity(t *testing.T) {
	raw := ScriptBytes()
	if len(raw) == 0 {
		t.Fatal("embedded runtime.min.js is empty")
	}
	if len(raw) != MinifiedSize() {
		t.Fatalf("len(ScriptBytes()) = %d, MinifiedSize() = %d", len(raw), MinifiedSize())
	}
	if !utf8.Valid(raw) {
		t.Fatal("embedded runtime.min.js is not valid UTF-8")
	}
	s := string(raw)
	low := strings.ToLower(s)
	for _, bad := range []string{"</script", "<!--", "-->"} {
		if strings.Contains(low, bad) {
			t.Fatalf("embedded runtime.min.js contains unsafe HTML sequence %q", bad)
		}
	}
	// Guard against accidental bloat: runtime must stay lightweight for inline HTML injection.
	const maxMinifiedBytes = 16 * 1024
	if len(raw) > maxMinifiedBytes {
		t.Fatalf("runtime.min.js is %d bytes, exceeding budget %d", len(raw), maxMinifiedBytes)
	}
	t.Logf("runtime.min.js size: %d bytes", len(raw))
}

func TestInlineScriptFormatAndConfig(t *testing.T) {
	ns := Namespace("art_abc")
	script := InlineScript(ns, "/s/tok123", false)
	if !strings.HasPrefix(script, "<script>") || !strings.HasSuffix(script, ");</script>") {
		t.Fatalf("unexpected script wrapper: prefix=%q suffix=%q", script[:16], script[len(script)-20:])
	}

	// Extract embedded config JSON from the trailing "(window,<json>);</script>".
	cfgMarker := "(window,"
	idx := strings.LastIndex(script, cfgMarker)
	if idx < 0 {
		t.Fatal("missing (window,<cfg>) invocation in InlineScript output")
	}
	cfgRaw := script[idx+len(cfgMarker) : len(script)-len(");</script>")]
	var cfg inlineConfig
	if err := json.Unmarshal([]byte(cfgRaw), &cfg); err != nil {
		t.Fatalf("unmarshal embedded config JSON: %v", err)
	}
	if cfg.Namespace != ns {
		t.Fatalf("cfg.Namespace = %q, want %q", cfg.Namespace, ns)
	}
	if cfg.BasePath != "/s/tok123/" {
		t.Fatalf("cfg.BasePath = %q, want %q", cfg.BasePath, "/s/tok123/")
	}
	if cfg.Preview {
		t.Fatal("cfg.Preview = true, want false")
	}

	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		tuple, ok := cfg.Strings[string(lang)]
		if !ok {
			t.Fatalf("missing locale %q in embedded strings", lang)
		}
		signIn, publicNotice, unavailable := tuple[0], tuple[1], tuple[2]
		if strings.TrimSpace(signIn) == "" || strings.TrimSpace(publicNotice) == "" || strings.TrimSpace(unavailable) == "" {
			t.Fatalf("empty localized string for %q: %#v", lang, tuple)
		}
		if strings.Contains(strings.ToLower(signIn), "persona") {
			t.Fatalf("sign-in badge tooltip for %q must not contain product name: %q", lang, signIn)
		}
		if strings.Contains(strings.ToLower(unavailable), "hub") {
			t.Fatalf("unavailable message for %q must not mention hub: %q", lang, unavailable)
		}
	}

	// Empty namespace falls back to Namespace(""), and preview flag propagates.
	prevScript := InlineScript("", "/p/prevtok/", true)
	idx = strings.LastIndex(prevScript, cfgMarker)
	var prevCfg inlineConfig
	if err := json.Unmarshal([]byte(prevScript[idx+len(cfgMarker):len(prevScript)-len(");</script>")]), &prevCfg); err != nil {
		t.Fatalf("unmarshal preview config JSON: %v", err)
	}
	if prevCfg.Namespace != Namespace("") {
		t.Fatalf("empty namespace fallback = %q, want %q", prevCfg.Namespace, Namespace(""))
	}
	if prevCfg.BasePath != "/p/prevtok/" || !prevCfg.Preview {
		t.Fatalf("unexpected preview config: %#v", prevCfg)
	}
}

func TestInlineScriptEscapesBreakoutSequences(t *testing.T) {
	evilNS := `a"</script><script>alert(1)</script><!--`
	evilBase := `/s/x</SCRIPT>` + "\u2028\u2029"
	out := InlineScript(evilNS, evilBase, false)
	low := strings.ToLower(out)
	if strings.Count(low, "<script") != 1 || strings.Count(low, "</script>") != 1 {
		t.Fatalf("InlineScript failed to escape script tags cleanly: open=%d close=%d",
			strings.Count(low, "<script"), strings.Count(low, "</script>"))
	}
	if strings.Contains(out, "\u2028") || strings.Contains(out, "\u2029") {
		t.Fatal("InlineScript left raw Unicode line separators unescaped")
	}
}
