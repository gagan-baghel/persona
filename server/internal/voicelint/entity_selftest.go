package voicelint

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/proto"
)

//go:embed entity_selftest_fixtures.json
var entitySelfTestJSON []byte

type entitySelfTestCase struct {
	Name           string                       `json:"name"`
	Category       string                       `json:"category"`
	Text           string                       `json:"text"`
	Audience       string                       `json:"audience,omitempty"`
	Autolinks      []string                     `json:"autolinks,omitempty"`
	HandlePrefixes []string                     `json:"handle_prefixes,omitempty"`
	HumanRefs      []string                     `json:"human_refs,omitempty"`
	Expect         []proto.VoiceLintObservation `json:"expect,omitempty"`
}

type entitySelfTestFile struct {
	Cases []entitySelfTestCase `json:"cases"`
}

var (
	entitySelfTestOnce  sync.Once
	entitySelfTestCases []entitySelfTestCase
	entitySelfTestErr   error
)

func loadEntitySelfTestCases() ([]entitySelfTestCase, error) {
	entitySelfTestOnce.Do(func() {
		var f entitySelfTestFile
		if err := json.Unmarshal(entitySelfTestJSON, &f); err != nil {
			entitySelfTestErr = fmt.Errorf("voicelint selftest: decode embedded fixtures: %w", err)
			return
		}
		if len(f.Cases) == 0 {
			entitySelfTestErr = fmt.Errorf("voicelint selftest: embedded fixture corpus is empty")
			return
		}
		entitySelfTestCases = f.Cases
	})
	return entitySelfTestCases, entitySelfTestErr
}

// SelfTestCount returns the number of golden test cases in the embedded entity-scanner corpus.
func SelfTestCount() int {
	cases, err := loadEntitySelfTestCases()
	if err != nil {
		return 0
	}
	return len(cases)
}

// SelfTest executes every embedded golden fixture against ScanEntityIDs and returns a descriptive error
// on the first mismatch or schema violation.
func SelfTest() error {
	cases, err := loadEntitySelfTestCases()
	if err != nil {
		return err
	}
	var failures []string
	seen := make(map[string]bool, len(cases))
	for i, tc := range cases {
		if strings.TrimSpace(tc.Name) == "" {
			failures = append(failures, fmt.Sprintf("case[%d]: empty name", i))
			continue
		}
		if seen[tc.Name] {
			failures = append(failures, fmt.Sprintf("%s: duplicate fixture name", tc.Name))
			continue
		}
		seen[tc.Name] = true
		for _, want := range tc.Expect {
			if !want.Code.Valid() || want.Count < 1 {
				failures = append(failures, fmt.Sprintf("%s: invalid expected observation %+v", tc.Name, want))
			}
		}

		var opts []EntityOption
		if tc.Audience != "" {
			opts = append(opts, WithEntityAudience(tc.Audience))
		}
		if len(tc.Autolinks) > 0 {
			opts = append(opts, WithAutolinks(tc.Autolinks))
		}
		if len(tc.HandlePrefixes) > 0 {
			opts = append(opts, WithHandlePrefixes(tc.HandlePrefixes))
		}
		if len(tc.HumanRefs) > 0 {
			opts = append(opts, WithHumanRefs(tc.HumanRefs))
		}

		got := ScanEntityIDs(tc.Text, opts...)
		want := normalizeExpectedObservations(tc.Expect)
		if !slices.Equal(got, want) {
			failures = append(failures, fmt.Sprintf("%s: got %+v, want %+v", tc.Name, got, want))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("voicelint selftest: %d/%d failed:\n  %s", len(failures), len(cases), strings.Join(failures, "\n  "))
	}
	return nil
}

func normalizeExpectedObservations(in []proto.VoiceLintObservation) []proto.VoiceLintObservation {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.SortFunc(out, func(a, b proto.VoiceLintObservation) int {
		return strings.Compare(string(a.Code), string(b.Code))
	})
	return out
}
