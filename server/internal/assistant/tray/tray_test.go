package tray

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The shared cases (spec/fixtures/entries/README.md): the web, Android and Apple replay cases.json; the web and this
// package replay the tray of both files.
const (
	entriesCases = "../../../../spec/fixtures/entries/cases.json"
	trayCases    = "../../../../spec/fixtures/entries/tray/cases.json"
)

type fixtureCase struct {
	Name     string                  `json:"name"`
	Input    assistantwire.TrayInput `json:"input"`
	Expected struct {
		NeedsYou []string                               `json:"needs_you"`
		Running  []string                               `json:"running"`
		Shelved  []string                               `json:"shelved"`
		Review   []string                               `json:"web_review"`
		Parked   []string                               `json:"web_parked"`
		Verify   []string                               `json:"web_verify"`
		Finished []string                               `json:"finished"`
		Tray     *assistantwire.ConversationTrayEntries `json:"tray"`
	} `json:"expected"`
}

func readCases(t *testing.T, path string) []fixtureCase {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Version int           `json:"version"`
		Cases   []fixtureCase `json:"cases"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if f.Version != 1 || len(f.Cases) == 0 {
		t.Fatalf("%s: version %d, %d cases", path, f.Version, len(f.Cases))
	}
	return f.Cases
}

func keys(rows []*row) []string {
	out := []string{}
	for _, r := range rows {
		out = append(out, r.key)
	}
	return out
}

// TestTheTrayIsTheWebsTray replays every case's tray: each entry's rows, roots, uncounted and fresh rows and number.
func TestTheTrayIsTheWebsTray(t *testing.T) {
	for _, path := range []string{entriesCases, trayCases} {
		for _, c := range readCases(t, path) {
			t.Run(c.Name, func(t *testing.T) {
				if c.Expected.Tray == nil {
					t.Fatal("the case has no expected.tray")
				}
				got := Sort(c.Input, time.UTC)
				if !jsonEqual(t, got, *c.Expected.Tray) {
					g, _ := json.Marshal(got)
					w, _ := json.Marshal(c.Expected.Tray)
					t.Errorf("tray\n got  %s\n want %s", g, w)
				}
			})
		}
	}
}

// TestTheSplitIsTheWebsSplit replays the cases' entries as the web reads them: Needs you, In progress and its shelved
// rows without what the web lists under Persona reviewing, Parked and To verify, and Finished.
func TestTheSplitIsTheWebsSplit(t *testing.T) {
	for _, c := range readCases(t, entriesCases) {
		t.Run(c.Name, func(t *testing.T) {
			in := c.Input
			b := newBook(pointers(in.Sessions), in.Interactions, in.Now, in.SideFold)
			e := b.splitAnalysis(&in, time.UTC, Analyze(in.Todos, in.Now))
			web := slices.Concat(c.Expected.Review, c.Expected.Parked, c.Expected.Verify)
			shared := func(list []string) []string {
				out := []string{}
				for _, k := range list {
					if !slices.Contains(web, k) {
						out = append(out, k)
					}
				}
				return out
			}
			for _, check := range []struct {
				name      string
				got, want []string
			}{
				{"needs you", keys(e.needsYou), shared(c.Expected.NeedsYou)},
				{"running", keys(e.running), shared(c.Expected.Running)},
				{"shelved", keys(e.shelved), shared(c.Expected.Shelved)},
				{"review", keys(e.review), orEmpty(c.Expected.Review)},
				{"parked", keys(e.parked), orEmpty(c.Expected.Parked)},
				{"verify", keys(e.verify), orEmpty(c.Expected.Verify)},
				{"finished", keys(e.finished), orEmpty(c.Expected.Finished)},
			} {
				if !slices.Equal(check.got, check.want) {
					t.Errorf("%s: got %q, want %q", check.name, check.got, check.want)
				}
			}
		})
	}
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// jsonEqual compares two values as the wire writes them.
func jsonEqual(t *testing.T, a, b any) bool {
	t.Helper()
	ja, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	jb, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(ja) == string(jb)
}

// TestAnEntryListsAtMostItsBound keeps each list to rowsMost and counts the rest in more.
func TestAnEntryListsAtMostItsBound(t *testing.T) {
	e := &assistantwire.ConversationTrayEntry{N: 250}
	for range 250 {
		e.Rows = append(e.Rows, assistantwire.ConversationTrayRow{Key: "task:t"})
	}
	for range 210 {
		e.Shelved = append(e.Shelved, assistantwire.ConversationTrayRow{Key: "task:s"})
	}
	bound(e)
	if len(e.Rows) != rowsMost || len(e.Shelved) != rowsMost || e.More != 60 || e.N != 250 {
		t.Fatalf("rows %d, shelved %d, more %d, n %d", len(e.Rows), len(e.Shelved), e.More, e.N)
	}
}

// TestLocaleCompareIsTheWebsOrder pins the ASCII order the web's localeCompare gives the ids it breaks ties with: the
// list as Node (en-US) sorts it.
func TestLocaleCompareIsTheWebsOrder(t *testing.T) {
	ordered := []string{"a b", "a_b", "a-b", "a:1", "a.b", "a/b", "a#b", "a~b", "a$b", "a1", "ab", "aB", "Ab", "b", "plan:p:0", "task:t"}
	for i := range ordered {
		for j := range ordered {
			if got := sign(int64(localeCompare(ordered[i], ordered[j]))); got != sign(int64(i-j)) {
				t.Errorf("localeCompare(%q, %q) = %d, want %d", ordered[i], ordered[j], got, sign(int64(i-j)))
			}
		}
	}
}
