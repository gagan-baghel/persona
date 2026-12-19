package toolschema

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/toolfold"
)

func TestFingerprintContract(t *testing.T) {
	const raw = `{"title":"Name","properties":{"description":{"type":"string","description":"Name"},"options":{"items":{"oneOf":[{"description":"Name","enum":["A","B"]}]}}},"const":{"description":"data"},"examples":["Name"],"required":["description"]}`
	hash := Fingerprint([]byte(raw))
	if hash == "" || hash != Fingerprint([]byte(strings.ReplaceAll(raw, "Name", "Updated copy"))) {
		t.Fatal("annotations changed the contract")
	}
	for _, pair := range [][2]string{{"string", "number"}, {"data", "value"}, {`"A"`, `"C"`}, {`"description":{`, `"summary":{`}, {`["description"]`, `[]`}} {
		if Fingerprint([]byte(strings.Replace(raw, pair[0], pair[1], 1))) == hash {
			t.Fatalf("ignored contract edit %v", pair)
		}
	}
}

func TestFingerprintDecisionLanguages(t *testing.T) {
	for _, name := range []string{"ask_user", "task_review", "ask_escalate"} {
		for _, sota := range []bool{false, true} {
			for _, compact := range []bool{false, true} {
				var want string
				for _, lang := range []string{"en", "ja", "zh-Hans"} {
					tool := prompts.Tool(name, lang)
					if sota {
						tool = prompts.SOTATool(name, lang)
					}
					raw := Portable(tool.InputSchema)
					if compact {
						raw = toolfold.CompactSchema(raw)
					}
					got := Fingerprint(raw)
					if got == "" || want != "" && want != got {
						t.Fatalf("%s %s sota=%v compact=%v: %s != %s", name, lang, sota, compact, got, want)
					}
					want = got
				}
			}
		}
	}
}
