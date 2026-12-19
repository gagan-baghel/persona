package wire

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestWebBundleValuesPreserveExplicitNull(t *testing.T) {
	for _, input := range []string{`null`, `false`, `0`, `""`, `[1,{"a":true}]`, `{"ids":[1,2]}`} {
		var request UIQueryParams
		if err := json.Unmarshal([]byte(`{"params":`+input+`}`), &request); err != nil || string(request.Params) != input {
			t.Fatalf("input %s: %s, %v", input, request.Params, err)
		}
		encoded, err := json.Marshal(UIBundleActionResult{Data: request.Params})
		if err != nil || string(encoded) != `{"data":`+input+`}` {
			t.Fatalf("output %s: %s, %v", input, encoded, err)
		}
		if err := ValidateJSON("UIQueryResult", encoded); err != nil {
			t.Fatalf("schema rejected %s: %v", encoded, err)
		}
	}
	if encoded, err := json.Marshal(UIBundleActionResult{}); err != nil || string(encoded) != `{}` {
		t.Fatalf("omitted data: %s, %v", encoded, err)
	}
}

func TestWebBundleVerificationSchema(t *testing.T) {
	for _, policy := range []string{"biometric", "biometric_or_confirm", "", "confirm", "unknown"} {
		raw := fmt.Appendf(nil, `{"verify":%q}`, policy)
		if err := ValidateJSON("WebBundleActionMetadata", raw); (err == nil) != WebBundleVerification(policy).Valid() {
			t.Fatalf("verification %q: %v", policy, err)
		}
	}
}

func TestWebBundleFileLimits(t *testing.T) {
	page := WebBundle{Tier: WebBundleTierStatic, Entry: "index.html"}
	file := WebBundleFile{Path: page.Entry, Bytes: WebBundleFileBytesMost, Sha256: strings.Repeat("a", 64)}
	page.Files = append(page.Files, file)
	check := func(valid bool) {
		t.Helper()
		raw, err := json.Marshal(page)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateJSON("WebBundle", raw); (err == nil) != valid {
			t.Fatalf("%d files, %d entry bytes: %v, want valid=%t", len(page.Files), page.Files[0].Bytes, err, valid)
		}
	}
	check(true)
	page.Files[0].Bytes++
	check(false)
	page.Files[0].Bytes = 1
	file.Bytes = 0
	for index := 1; index <= WebBundleFilesMost; index++ {
		file.Path = fmt.Sprintf("scripts/%03d.js", index)
		page.Files = append(page.Files, file)
		if len(page.Files) == WebBundleFilesMost {
			check(true)
		}
	}
	check(false)
}
