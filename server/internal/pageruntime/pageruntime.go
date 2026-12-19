package pageruntime

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/i18n"
)

//go:generate node ../../../scripts/gen/page_runtime.mjs

//go:embed runtime.min.js
var runtimeMinJS string

const (
	namespaceHexLen        = 12
	publishedNamespaceSalt = "persona-page:"
	previewNamespaceSalt   = "persona-preview:"
)

var (
	stringsOnce sync.Once
	stringsMap  map[string][3]string
)

// localizedStrings returns the compact per-locale copy tuples for the inline runtime.
// The three keys are read via explicit literal i18n.T calls so server/internal/i18n
// catalog and call-site tests keep en, zh-Hans, and ja in lockstep.
func localizedStrings() map[string][3]string {
	stringsOnce.Do(func() {
		langs := []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja}
		out := make(map[string][3]string, len(langs))
		for _, lang := range langs {
			out[string(lang)] = [3]string{
				i18n.T(lang, "pageruntime.owner_sign_in"),
				i18n.T(lang, "pageruntime.public_write_notice"),
				i18n.T(lang, "pageruntime.storage_unavailable"),
			}
		}
		stringsMap = out
	})
	return stringsMap
}

// Namespace returns the stable 12-hex-character browser storage namespace for a
// published page: sha256("persona-page:" + artifactID)[:12]. Because it depends on
// artifactID rather than the public link token, republishing with a new link keeps
// browser-local data intact.
func Namespace(artifactID string) string {
	sum := sha256.Sum256([]byte(publishedNamespaceSalt + artifactID))
	return hex.EncodeToString(sum[:])[:namespaceHexLen]
}

// PreviewNamespace returns a 12-hex-character browser storage namespace for a
// pre-publish preview token, domain-separated from published page namespaces.
func PreviewNamespace(previewToken string) string {
	sum := sha256.Sum256([]byte(previewNamespaceSalt + previewToken))
	return hex.EncodeToString(sum[:])[:namespaceHexLen]
}

// ScriptBytes returns a copy of the embedded minified single-file runtime JS
// (the IIFE function expression before config invocation).
func ScriptBytes() []byte {
	return []byte(runtimeMinJS)
}

// MinifiedSize returns the byte length of the embedded minified runtime JS.
func MinifiedSize() int {
	return len(runtimeMinJS)
}

type inlineConfig struct {
	Namespace string               `json:"n"`
	BasePath  string               `json:"b"`
	Preview   bool                 `json:"p"`
	Strings   map[string][3]string `json:"t"`
}

// InlineScript returns the complete inline <script>…</script> element to inject
// before any page script in a published HTML document or pre-publish preview.
//
//   - namespace: per-page storage namespace (typically from Namespace(artifactID)
//     or PreviewNamespace(previewToken)). Empty falls back to Namespace("").
//   - basePath: page base path on the publishing origin (e.g. "/s/<token>/" or
//     "/p/<preview_token>/"). A trailing slash is appended when non-empty.
//   - preview: true for pre-publish previews (routes localStorage onto
//     sessionStorage and disables owner sign-in UI).
//
// Wire contract expected on basePath:
//   - GET  __state/_session              -> { mode, canWriteMine|can_write_mine, canWritePublic|can_write_public }
//   - GET  __state/_quota                -> { usedBytes, maxBytes, usedKeys, maxKeys, maxValueBytes } (camel or snake)
//   - GET  __state/{scope}/item?key=     -> item JSON (updatedAt|updated_at); 204 / 200 null|{found:false} / 404 KEY_NOT_FOUND => null
//   - PUT  __state/{scope}/item?key=     -> {"value": ...}, optional If-Match: "<rev>"
//   - DELETE __state/{scope}/item?key=   -> optional If-Match: "<rev>", returns { deleted } or 204
//   - POST __state/{scope}/batch-get     -> {"keys": [...]} (up to 50)
//   - GET  __state/{scope}/list          -> ?prefix=&limit=&cursor=&include_values=1
//   - GET  __persona/login?return_to=    -> sign-in redirect
//   - POST __persona/logout              -> revoke current owner browser session
//
// All __state/* and __persona/logout fetches carry header X-Persona-State: 1.
func InlineScript(namespace, basePath string, preview bool) string {
	if namespace == "" {
		namespace = Namespace("")
	}
	if basePath != "" && !strings.HasSuffix(basePath, "/") {
		basePath += "/"
	}
	cfgJSON, err := json.Marshal(inlineConfig{
		Namespace: namespace,
		BasePath:  basePath,
		Preview:   preview,
		Strings:   localizedStrings(),
	})
	if err != nil {
		// inlineConfig contains only strings, bool, and string-array map; Marshal cannot fail.
		panic(err)
	}
	var b strings.Builder
	b.Grow(len("<script>") + len(runtimeMinJS) + len("(window,") + len(cfgJSON) + len(");</script>"))
	b.WriteString("<script>")
	b.WriteString(runtimeMinJS)
	b.WriteString("(window,")
	b.Write(cfgJSON)
	b.WriteString(");</script>")
	return b.String()
}
