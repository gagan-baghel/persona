package proto

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// legacyAssistantEntry is AssistantEntry before its id, enum and expiry
// fields gained named types. It pins the wire bytes the typed fields must keep.
type legacyAssistantEntry struct {
	OriginSpace string                  `json:"origin_space"`
	Category    []string                `json:"category"`
	ID          string                  `json:"id"`
	Type        string                  `json:"type"`
	Text        string                  `json:"text"`
	Quote       string                  `json:"quote"`
	Source      legacyEntrySource       `json:"source"`
	RelayedVia  []string                `json:"relayed_via"`
	Scope       AssistantEntryScope     `json:"scope"`
	At          time.Time               `json:"at"`
	ExpiresAt   *time.Time              `json:"expires_at"`
	Supersedes  string                  `json:"supersedes"`
	Trust       string                  `json:"trust"`
	Status      string                  `json:"status"`
	By          string                  `json:"by"`
	Tag         []string                `json:"tag"`
	Decision    *AssistantEntryDecision `json:"decision,omitempty"`
	ExtID       string                  `json:"ext_id,omitempty"`
}

type legacyEntrySource struct {
	Machine string `json:"machine"`
	Session string `json:"session"`
	Message string `json:"msg_uuid,omitempty"`
	Card    string `json:"card_id,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
}

type legacyEntriesParams struct {
	After  string                     `json:"after,omitempty"`
	Limit  int                        `json:"limit,omitempty"`
	By     string                     `json:"by,omitempty"`
	Trust  string                     `json:"trust,omitempty"`
	Status string                     `json:"status,omitempty"`
	Scope  *AssistantEntryScopeFilter `json:"scope,omitempty"`
	Tag    string                     `json:"tag,omitempty"`
	Type   string                     `json:"type,omitempty"`
}

type legacyEntriesChanged struct {
	ID       string `json:"id"`
	RecordID string `json:"record_id"`
	Status   string `json:"status"`
}

// TestAssistantEntryFieldTypeLocks fails to compile when a typed field falls
// back to its bare form; the reflection half pins the JSON tags and the
// tri-state *bool and raw-json neighbours that must not move.
func TestAssistantEntryFieldTypeLocks(t *testing.T) {
	var e AssistantEntry
	var p AssistantEntriesParams
	var c AssistantEntriesChanged
	var s AssistantEntrySource
	var d AssistantEntryDecision
	var f AssistantEntryScopeFilter
	var _ AssistantEntryID = e.ID
	var _ AssistantEntryType = e.Type
	var _ AssistantEntryStatus = e.Status
	var _ AssistantEntryExtID = e.ExtID
	var _ time.Time = e.ExpiresAt
	var _ AssistantEntryCardID = s.Card
	var _ AssistantEntryStatus = p.Status
	var _ AssistantEntryType = p.Type
	var _ AssistantEntryID = c.ID
	var _ AssistantEntryID = c.RecordID
	var _ AssistantEntryStatus = c.Status
	var _ *bool = d.Reversible
	var _ *bool = f.Personal

	for _, typ := range []reflect.Type{
		reflect.TypeFor[AssistantEntryID](), reflect.TypeFor[AssistantEntryExtID](),
		reflect.TypeFor[AssistantEntryCardID](), reflect.TypeFor[AssistantEntryStatus](),
		reflect.TypeFor[AssistantEntryType](),
	} {
		if typ.Kind() != reflect.String || typ.Name() == "string" {
			t.Errorf("%v must stay a named string-backed type", typ)
		}
	}
	field, ok := reflect.TypeFor[AssistantEntry]().FieldByName("ExpiresAt")
	if !ok || field.Tag.Get("json") != "expires_at" {
		t.Errorf("ExpiresAt tag = %q, want expires_at (required key; MarshalJSON emits null when zero)", field.Tag.Get("json"))
	}
	entryTags := map[string]string{}
	entryType := reflect.TypeFor[AssistantEntry]()
	for i := 0; i < entryType.NumField(); i++ {
		entryTags[entryType.Field(i).Name] = entryType.Field(i).Tag.Get("json")
	}
	for name, want := range map[string]string{
		"ID":         "id",
		"ExtID":      "ext_id,omitempty",
		"Type":       "type",
		"Status":     "status",
		"Decision":   "decision,omitempty",
		"ExpiresAt":  "expires_at",
		"Supersedes": "supersedes",
	} {
		if entryTags[name] != want {
			t.Errorf("AssistantEntry.%s tag = %q, want %q", name, entryTags[name], want)
		}
	}
	sourceTags := map[string]string{}
	sourceType := reflect.TypeFor[AssistantEntrySource]()
	for i := 0; i < sourceType.NumField(); i++ {
		sourceTags[sourceType.Field(i).Name] = sourceType.Field(i).Tag.Get("json")
	}
	if sourceTags["Card"] != "card_id,omitempty" {
		t.Errorf("AssistantEntrySource.Card tag = %q, want card_id,omitempty", sourceTags["Card"])
	}
}

// TestAssistantEntryWireBytesRoundTrip decodes and re-encodes ledger lines
// with both the legacy bare shapes and the typed ones: the decoded values must
// agree and the encoded bytes must be identical.
func TestAssistantEntryWireBytesRoundTrip(t *testing.T) {
	for _, line := range []string{
		`{}`,
		`{"origin_space":"health","category":["health"],"id":"entry-1","type":"decision","text":"Stage it","quote":"Stage it","source":{"machine":"m1","session":"s1","msg_uuid":"u1","card_id":"card-1","file":"f","line":3},"relayed_via":["s2"],"scope":{"executor":"system","machine":["m1"],"project":[],"personal":true},"at":"2026-11-01T10:00:00Z","expires_at":"2026-12-01T10:00:00.123456789Z","supersedes":"entry-0","trust":"user_verbatim","status":"active","by":"user","tag":["import"],"decision":{"options":["a"],"selected":["a"],"rejected":[],"reason":"why","reversible":true},"ext_id":"pub-1"}`,
		`{"id":"entry-2","type":"fact","status":"superseded","at":"2026-11-01T10:00:00Z","expires_at":null}`,
		`{"id":"entry-3","type":"future_kind","status":"archived_by_future","trust":"future_trust","at":"2026-11-01T10:00:00Z","expires_at":null,"decision":{"options":null,"selected":null,"rejected":null,"reason":"","reversible":null}}`,
		`{"id":"entry-4","type":"rule","status":"expired","at":"2026-11-01T10:00:00Z","expires_at":"2026-11-02T10:00:00Z","ext_id":""}`,
	} {
		var old legacyAssistantEntry
		if err := json.Unmarshal([]byte(line), &old); err != nil {
			t.Fatalf("legacy decode of %s: %v", line, err)
		}
		var got AssistantEntry
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatalf("typed decode of %s: %v", line, err)
		}
		if !sameEntryAsLegacy(t, got, old) {
			t.Errorf("%s decoded differently:\nnew: %+v\nold: %+v", line, got, old)
		}
		want, err := json.Marshal(old)
		if err != nil {
			t.Fatalf("legacy encode of %s: %v", line, err)
		}
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatalf("typed encode of %s: %v", line, err)
		}
		if !bytes.Equal(encoded, want) {
			t.Errorf("%s encoded differently:\nnew: %s\nold: %s", line, encoded, want)
		}
	}
}

func sameEntryAsLegacy(t *testing.T, got AssistantEntry, old legacyAssistantEntry) bool {
	t.Helper()
	if string(got.ID) != old.ID || string(got.Type) != old.Type || string(got.Status) != old.Status ||
		string(got.ExtID) != old.ExtID || string(got.Source.Card) != old.Source.Card ||
		got.OriginSpace != old.OriginSpace || got.Text != old.Text || got.Quote != old.Quote ||
		got.Supersedes != old.Supersedes || got.Trust != old.Trust || got.By != old.By ||
		!got.At.Equal(old.At) || got.Source.Machine != old.Source.Machine ||
		got.Source.Session != old.Source.Session || got.Source.Message != old.Source.Message ||
		got.Source.File != old.Source.File || got.Source.Line != old.Source.Line {
		return false
	}
	if !reflect.DeepEqual(got.Category, old.Category) || !reflect.DeepEqual(got.RelayedVia, old.RelayedVia) ||
		!reflect.DeepEqual(got.Tag, old.Tag) || !reflect.DeepEqual(got.Scope, old.Scope) ||
		!reflect.DeepEqual(got.Decision, old.Decision) {
		return false
	}
	if (old.ExpiresAt == nil) != got.ExpiresAt.IsZero() {
		return false
	}
	return old.ExpiresAt == nil || old.ExpiresAt.Equal(got.ExpiresAt)
}

// TestAssistantEntryZeroWire pins the whole zero-value encoding, key order
// included: expires_at stays a present null between at and supersedes, and the
// mirror inside MarshalJSON cannot silently drop a non-omitempty field.
func TestAssistantEntryZeroWire(t *testing.T) {
	got, err := json.Marshal(AssistantEntry{})
	if err != nil {
		t.Fatal(err)
	}
	want := `{"origin_space":"","category":null,"id":"","type":"","text":"","quote":"",` +
		`"source":{"machine":"","session":""},"relayed_via":null,` +
		`"scope":{"executor":"","machine":null,"project":null,"personal":false},` +
		`"at":"0001-01-01T00:00:00Z","expires_at":null,"supersedes":"","trust":"","status":"","by":"","tag":null}`
	if string(got) != want {
		t.Errorf("zero entry wire =\n%s\nwant\n%s", got, want)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(got, &keys); err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeFor[AssistantEntry]()
	for i := 0; i < typ.NumField(); i++ {
		tag := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		opts := typ.Field(i).Tag.Get("json")
		if tag == "-" || strings.Contains(opts, "omitempty") {
			continue
		}
		if _, ok := keys[tag]; !ok {
			t.Errorf("zero entry lost non-omitempty key %q", tag)
		}
	}
}

// TestAssistantEntryExpiresAtReuse covers the former *time.Time decode
// contract on a reused receiver: absent keeps the deadline, null clears it,
// keys match case-insensitively and the last duplicate wins. Each case also
// runs against the legacy pointer shape to prove the behaviours agree.
func TestAssistantEntryExpiresAtReuse(t *testing.T) {
	seed := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	stamp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, tc := range []struct {
		name string
		data string
	}{
		{"absent keeps", `{"id":"entry-9"}`},
		{"null clears", `{"expires_at":null}`},
		{"upper key null clears", `{"EXPIRES_AT":null}`},
		{"mixed key null clears", `{"Expires_At":null}`},
		{"value replaces", `{"expires_at":"2027-01-02T03:04:05Z"}`},
		{"upper key value replaces", `{"EXPIRES_AT":"2027-01-02T03:04:05Z"}`},
		{"last duplicate null clears", `{"expires_at":"2027-01-02T03:04:05Z","expires_at":null}`},
		{"last duplicate value wins", `{"expires_at":null,"expires_at":"2027-01-02T03:04:05Z"}`},
		{"cross case last null clears", `{"expires_at":"2027-01-02T03:04:05Z","EXPIRES_AT":null}`},
		{"cross case last value wins", `{"EXPIRES_AT":null,"expires_at":"2027-01-02T03:04:05Z"}`},
		{"nested nulls are not the deadline", `{"decision":{"options":["a"],"selected":null,"rejected":null,"reason":"","reversible":null}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := AssistantEntry{ExpiresAt: seed}
			if err := json.Unmarshal([]byte(tc.data), &e); err != nil {
				t.Fatal(err)
			}
			old := legacyAssistantEntry{ExpiresAt: &seed}
			if err := json.Unmarshal([]byte(tc.data), &old); err != nil {
				t.Fatal(err)
			}
			if (old.ExpiresAt == nil) != e.ExpiresAt.IsZero() {
				t.Fatalf("legacy nil = %v, typed zero = %v; want agreement", old.ExpiresAt == nil, e.ExpiresAt.IsZero())
			}
			if old.ExpiresAt != nil && !old.ExpiresAt.Equal(e.ExpiresAt) {
				t.Fatalf("legacy %v, typed %v", old.ExpiresAt, e.ExpiresAt)
			}
			switch tc.name {
			case "absent keeps", "nested nulls are not the deadline":
				if !e.ExpiresAt.Equal(seed) {
					t.Errorf("absent expires_at changed the deadline to %v", e.ExpiresAt)
				}
			case "value replaces", "upper key value replaces", "last duplicate value wins", "cross case last value wins":
				if !e.ExpiresAt.Equal(stamp) {
					t.Errorf("deadline = %v, want %v", e.ExpiresAt, stamp)
				}
			default:
				if !e.ExpiresAt.IsZero() {
					t.Errorf("explicit null left deadline %v", e.ExpiresAt)
				}
			}
		})
	}
	for _, bad := range []string{`{"expires_at":123}`, `{"expires_at":"not-a-time"}`, `{"expires_at":true}`} {
		if json.Unmarshal([]byte(bad), &AssistantEntry{}) == nil {
			t.Errorf("%s decoded without an error", bad)
		}
		var old legacyAssistantEntry
		if json.Unmarshal([]byte(bad), &old) == nil {
			t.Errorf("legacy %s decoded without an error", bad)
		}
	}
}

// TestAssistantEntryEnumsPassUnknownThrough locks the open-world rule: values
// a newer hub invented still decode, stay readable and re-encode byte for byte.
func TestAssistantEntryEnumsPassUnknownThrough(t *testing.T) {
	for _, valid := range []AssistantEntryStatus{
		AssistantEntryStatusActive, AssistantEntryStatusSuperseded, AssistantEntryStatusExpired,
		AssistantEntryStatusWrong, AssistantEntryStatusAll,
	} {
		if !valid.Valid() {
			t.Errorf("status %q must be valid", valid)
		}
	}
	for _, invalid := range []AssistantEntryStatus{"", "All", "deleted", "ACTIVE"} {
		if invalid.Valid() {
			t.Errorf("status %q must be invalid", invalid)
		}
	}
	for _, valid := range []AssistantEntryType{
		AssistantEntryTypeFact, AssistantEntryTypePreference, AssistantEntryTypeRule, AssistantEntryTypeDecision,
	} {
		if !valid.Valid() {
			t.Errorf("type %q must be valid", valid)
		}
	}
	for _, invalid := range []AssistantEntryType{"", "Fact", "hypothesis"} {
		if invalid.Valid() {
			t.Errorf("type %q must be invalid", invalid)
		}
	}
}

// TestAssistantEntryUnmarshalStrict locks the write boundary decoder: it
// refuses unknown fields (including nested ones) while keeping the lenient
// storage decoder and the expires_at reuse contract, and it never rejects
// enum strings a newer hub invented.
func TestAssistantEntryUnmarshalStrict(t *testing.T) {
	for _, bad := range []string{
		`{"id":"entry-1","bogus":true}`,
		`{"id":"entry-1","source":{"machine":"m1","bogus":true}}`,
		`{"id":"entry-1","decision":{"reason":"why","bogus":true}}`,
		`{"id":"entry-1","scope":{"executor":"any","bogus":true}}`,
	} {
		var strict AssistantEntry
		if err := strict.UnmarshalJSONStrict([]byte(bad)); err == nil {
			t.Errorf("strict decode accepted unknown field: %s", bad)
		}
		// The storage read path stays lenient, so rolling upgrades keep
		// loading entries that carry fields this build does not know.
		var lenient AssistantEntry
		if err := json.Unmarshal([]byte(bad), &lenient); err != nil {
			t.Errorf("lenient decode rejected %s: %v", bad, err)
		}
	}
	// The strict decoder refuses trailing garbage and multi-value documents;
	// whitespace after the single object is not trailing data.
	for _, bad := range []string{
		`{"id":"e"}garbage`,
		`{"id":"e"}{"id":"f"}`,
	} {
		var strict AssistantEntry
		if err := strict.UnmarshalJSONStrict([]byte(bad)); err == nil {
			t.Errorf("strict decode accepted trailing data: %s", bad)
		}
	}
	var whitespace AssistantEntry
	if err := whitespace.UnmarshalJSONStrict([]byte("{\"id\":\"e\"}   \n")); err != nil {
		t.Fatalf("strict decode rejected trailing whitespace: %v", err)
	}
	// Unknown enum values still pass: Valid classifies, the decoder never rejects.
	var open AssistantEntry
	if err := open.UnmarshalJSONStrict([]byte(`{"id":"entry-1","type":"future_kind","status":"future_state"}`)); err != nil {
		t.Fatalf("strict decode rejected unknown enum values: %v", err)
	}
	if open.Type != AssistantEntryType("future_kind") || open.Status != AssistantEntryStatus("future_state") {
		t.Fatalf("unknown values not preserved: %+v", open)
	}
	// The reuse contract holds under the strict decoder too.
	seed := time.Date(2026, 12, 25, 8, 30, 0, 0, time.UTC)
	stamp := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	dupStamp := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		data string
		want time.Time
	}{
		{"absent keeps", `{"id":"entry-9"}`, seed},
		{"null clears", `{"expires_at":null}`, time.Time{}},
		{"value replaces", `{"expires_at":"2027-01-02T03:04:05Z"}`, stamp},
		{"upper key null clears", `{"EXPIRES_AT":null}`, time.Time{}},
		{"duplicate last null clears", `{"expires_at":"2026-12-01T00:00:00Z","expires_at":null}`, time.Time{}},
		{"duplicate last value wins", `{"expires_at":null,"expires_at":"2026-12-01T00:00:00Z"}`, dupStamp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := AssistantEntry{ExpiresAt: seed}
			if err := e.UnmarshalJSONStrict([]byte(tc.data)); err != nil {
				t.Fatal(err)
			}
			if !e.ExpiresAt.Equal(tc.want) {
				t.Errorf("ExpiresAt = %v, want %v", e.ExpiresAt, tc.want)
			}
		})
	}
}

// TestAssistantEntriesParamsAndChangedWire covers the list filter and the
// invalidation event against their legacy bare shapes, unknown values included.
func TestAssistantEntriesParamsAndChangedWire(t *testing.T) {
	for _, line := range []string{
		`{}`,
		`{"after":"cursor","limit":50,"by":"user","trust":"agent","status":"all","scope":{"executor":"system","machine":["m"],"project":["p"],"personal":false},"tag":"import","type":"decision"}`,
		`{"status":"future_filter","type":"future_kind"}`,
	} {
		var old legacyEntriesParams
		if err := json.Unmarshal([]byte(line), &old); err != nil {
			t.Fatal(err)
		}
		var got AssistantEntriesParams
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatal(err)
		}
		if string(got.Status) != old.Status || string(got.Type) != old.Type ||
			got.After != old.After || got.Limit != old.Limit || got.By != old.By ||
			got.Trust != old.Trust || got.Tag != old.Tag || !reflect.DeepEqual(got.Scope, old.Scope) {
			t.Errorf("%s decoded differently: %+v vs %+v", line, got, old)
		}
		want, _ := json.Marshal(old)
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(encoded, want) {
			t.Errorf("%s encoded differently:\nnew: %s\nold: %s", line, encoded, want)
		}
	}
	for _, line := range []string{
		`{"id":"entry-1","record_id":"entry-2","status":"wrong"}`,
		`{"id":"entry-1","record_id":"entry-2","status":"future_state"}`,
	} {
		var old legacyEntriesChanged
		if err := json.Unmarshal([]byte(line), &old); err != nil {
			t.Fatal(err)
		}
		var got AssistantEntriesChanged
		if err := json.Unmarshal([]byte(line), &got); err != nil {
			t.Fatal(err)
		}
		if string(got.ID) != old.ID || string(got.RecordID) != old.RecordID || string(got.Status) != old.Status {
			t.Errorf("%s decoded differently: %+v vs %+v", line, got, old)
		}
		want, _ := json.Marshal(old)
		encoded, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(encoded, want) {
			t.Errorf("%s encoded differently:\nnew: %s\nold: %s", line, encoded, want)
		}
	}
}
