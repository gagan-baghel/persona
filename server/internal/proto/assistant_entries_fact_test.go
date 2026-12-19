package proto

import (
	"encoding/json"
	"strings"
	"testing"
)

// fullFactEntry is a managed fact entry carrying every fact field and the nested vt block.
const fullFactEntryJSON = `{
  "id":"entry-fact-1","type":"fact","text":"Career level is synth-level-a.",
  "quote":"","source":{"machine":"m1","session":"s1"},
  "relayed_via":[],"scope":{"executor":"assistant","machine":[],"project":[],"personal":false},
  "at":"2026-12-06T10:00:00Z","expires_at":null,"supersedes":"","trust":"agent","status":"active",
  "by":"example-extension","tag":["factbook:career"],
  "fact":{
    "book":"career","slot":"career.level","kind":"state","value":"synth-level-a","qual":"as of 2026",
    "vt":{"f":"2026-01","t":"","p":"month","b":"stated"},
    "ch":"confirm","fp":"evt-0001","schema":"fact-v1"
  }
}`

func TestAssistantFactEntryWireRoundTrip(t *testing.T) {
	var e AssistantEntry
	if err := json.Unmarshal([]byte(fullFactEntryJSON), &e); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if e.Fact == nil {
		t.Fatal("fact part missing")
	}
	f := e.Fact
	if f.Book != "career" || f.Slot != "career.level" || string(f.Kind) != "state" || f.Value != "synth-level-a" ||
		f.Qual != "as of 2026" || f.Ch != "confirm" || f.Fp != "evt-0001" || f.Schema != "fact-v1" {
		t.Fatalf("fact fields: %+v", f)
	}
	if f.VT == nil || f.VT.F != "2026-01" || f.VT.T != "" || f.VT.P != "month" || f.VT.B != "stated" {
		t.Fatalf("vt: %+v", f.VT)
	}
	encoded, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var again AssistantEntry
	if err := json.Unmarshal(encoded, &again); err != nil {
		t.Fatalf("re-decode: %v", err)
	}
	if !jsonEqualFact(again.Fact, f) {
		t.Fatalf("round trip changed fact:\n%+v\nwant %+v", again.Fact, f)
	}
	// The fact block is present in the wire bytes with the contract JSON names.
	for _, want := range []string{`"fact":{`, `"book":"career"`, `"slot":"career.level"`, `"kind":"state"`,
		`"value":"synth-level-a"`, `"qual":"as of 2026"`, `"vt":{"f":"2026-01","p":"month","b":"stated"}`,
		`"ch":"confirm"`, `"fp":"evt-0001"`, `"schema":"fact-v1"`} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("encoded entry lacks %s:\n%s", want, encoded)
		}
	}
}

func jsonEqualFact(a, b *AssistantFactEntry) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Book != b.Book || a.Slot != b.Slot || a.Kind != b.Kind || a.Value != b.Value || a.Qual != b.Qual ||
		a.Ch != b.Ch || a.Fp != b.Fp || a.Schema != b.Schema {
		return false
	}
	if (a.VT == nil) != (b.VT == nil) {
		return false
	}
	if a.VT != nil && (a.VT.F != b.VT.F || a.VT.T != b.VT.T || a.VT.P != b.VT.P || a.VT.B != b.VT.B) {
		return false
	}
	return true
}

// TestAssistantFactBackwardCompatible pins that entries without a fact part encode exactly as before and legacy
// JSON without fact decodes with a nil Fact.
func TestAssistantFactBackwardCompatible(t *testing.T) {
	legacy := `{"id":"entry-old","type":"fact","text":"An old fact.","at":"2026-11-01T10:00:00Z","expires_at":null}`
	var e AssistantEntry
	if err := json.Unmarshal([]byte(legacy), &e); err != nil {
		t.Fatal(err)
	}
	if e.Fact != nil {
		t.Fatalf("legacy entry gained a fact part: %+v", e.Fact)
	}
	encoded, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), `"fact":`) {
		t.Fatalf("nil fact must be omitted: %s", encoded)
	}
	// A zero entry's pinned wire bytes are unchanged by the new optional field.
	zero, err := json.Marshal(AssistantEntry{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(zero), `"fact":`) {
		t.Fatalf("zero wire gained fact: %s", zero)
	}
}

// TestAssistantFactStrictUnknownFields locks the write boundary for the new nested blocks: an unknown key at the top
// level, inside fact or inside fact.vt is refused by UnmarshalJSONStrict, while the lenient storage decoder keeps
// loading (rolling upgrade).
func TestAssistantFactStrictUnknownFields(t *testing.T) {
	bad := map[string]string{
		"top level":   `{"id":"e1","fact":{"book":"b"},"bogus":true}`,
		"inside fact": `{"id":"e1","fact":{"book":"b","bogus":true}}`,
		"inside vt":   `{"id":"e1","fact":{"book":"b","vt":{"f":"2026","bogus":true}}}`,
	}
	for name, raw := range bad {
		var strict AssistantEntry
		if err := strict.UnmarshalJSONStrict([]byte(raw)); err == nil {
			t.Errorf("%s: strict decode accepted unknown field", name)
		}
		var lenient AssistantEntry
		if err := json.Unmarshal([]byte(raw), &lenient); err != nil {
			t.Errorf("%s: lenient decode rejected: %v", name, err)
		}
	}
	// A well-formed fact with all optional blocks absent passes strict.
	ok := `{"id":"e2","type":"fact","text":"x","fact":{"book":"b","slot":"s"}}`
	var e AssistantEntry
	if err := e.UnmarshalJSONStrict([]byte(ok)); err != nil {
		t.Fatalf("strict rejected well-formed fact: %v", err)
	}
	if e.Fact == nil || e.Fact.Book != "b" || e.Fact.Slot != "s" || e.Fact.VT != nil {
		t.Fatalf("fact decoded wrong: %+v", e.Fact)
	}
}

// TestAssistantFactChangedEventWire pins the event's optional factbook key.
func TestAssistantFactChangedEventWire(t *testing.T) {
	ev := AssistantEntriesChanged{ID: "entry-1", RecordID: "entry-2", Status: "active", Factbook: "career"}
	b, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"factbook":"career"`) || strings.Contains(string(b), `"rulebook"`) {
		t.Fatalf("event wire: %s", b)
	}
	var got AssistantEntriesChanged
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Factbook != "career" {
		t.Fatalf("factbook not decoded: %+v", got)
	}
}
