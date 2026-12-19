package startdefaults_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/startdefaults"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestValidMatcherIDAndValidateMatcherIDs(t *testing.T) {
	valid := []string{
		"lead-arch",
		"dir_1",
		"ns:dir.v2",
		"docs-site",
		"社群运营",
		strings.Repeat("a", startdefaults.MaxMatcherIDBytes),
	}
	for _, v := range valid {
		if !startdefaults.ValidMatcherID(v) {
			t.Errorf("ValidMatcherID(%q) = false, want true", v)
		}
	}

	invalid := []string{
		"",
		" ",
		" lead-arch",
		"lead-arch ",
		"a b",
		"a/b",
		"a\\b",
		"a\x00b",
		"a\nb",
		"<script>",
		"a?b=1",
		strings.Repeat("a", startdefaults.MaxMatcherIDBytes+1),
		string([]byte{0xff, 0xfe}),
	}
	for _, v := range invalid {
		if startdefaults.ValidMatcherID(v) {
			t.Errorf("ValidMatcherID(%q) = true, want false", v)
		}
	}

	if err := startdefaults.ValidateMatcherIDs("directions", []string{"d1", "社群运营", "d2"}, startdefaults.MaxDirections); err != nil {
		t.Fatalf("valid matcher list failed: %v", err)
	}
	if err := startdefaults.ValidateMatcherIDs("directions", []string{"d1", "d1"}, startdefaults.MaxDirections); err == nil {
		t.Fatal("duplicate direction accepted")
	}
	if err := startdefaults.ValidateMatcherIDs("projects", []string{"p1", "p1"}, startdefaults.MaxProjects); err == nil {
		t.Fatal("duplicate project accepted")
	}
	if err := startdefaults.ValidateMatcherIDs("directions", []string{""}, startdefaults.MaxDirections); err == nil {
		t.Fatal("empty direction accepted")
	}
	if err := startdefaults.ValidateMatcherIDs("projects", []string{"a/b"}, startdefaults.MaxProjects); err == nil {
		t.Fatal("slash project accepted")
	}
	tooMany := make([]string, startdefaults.MaxDirections+1)
	for i := range tooMany {
		tooMany[i] = "d" + strings.Repeat("a", i+1)
	}
	if err := startdefaults.ValidateMatcherIDs("directions", tooMany, startdefaults.MaxDirections); err == nil {
		t.Fatal("over-limit directions accepted")
	}
	if err := startdefaults.ValidateMatcherIDs("directions", tooMany[:startdefaults.MaxDirections], startdefaults.MaxDirections); err != nil {
		t.Fatalf("max-limit directions rejected: %v", err)
	}
}

func TestValidateRuleFieldsPresetAndExpiry(t *testing.T) {
	allowedSup := []string{"main", "leader"}
	allowedRoles := []string{"worker", "leader"}
	if err := startdefaults.ValidateRuleFields("rules[0]", true, []string{"leader"}, allowedSup, "worker", allowedRoles,
		[]string{"lead-arch"}, []string{"core-arch", "社群运营"}, "max", "boost", startdefaults.GoalFromDoneWhen, 2); err != nil {
		t.Fatalf("valid rule rejected: %v", err)
	}
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"empty then", startdefaults.ValidateRuleFields("r", false, nil, allowedSup, "", allowedRoles, nil, nil, "", "", "", 0)},
		{"unknown supervisor", startdefaults.ValidateRuleFields("r", true, []string{"owner"}, allowedSup, "", allowedRoles, nil, nil, "max", "", "", 0)},
		{"too many supervisors", startdefaults.ValidateRuleFields("r", true, []string{"main", "leader", "extra"}, allowedSup, "", allowedRoles, nil, nil, "max", "", "", 0)},
		{"unknown role", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "boss", allowedRoles, nil, nil, "max", "", "", 0)},
		{"bad direction", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "", allowedRoles, []string{"bad/dir"}, nil, "max", "", "", 0)},
		{"dup project", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "", allowedRoles, nil, []string{"p1", "p1"}, "max", "", "", 0)},
		{"bad effort", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "", allowedRoles, nil, nil, "banana", "", "", 0)},
		{"bad agy_mode", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "", allowedRoles, nil, nil, "", "swarm", "", 0)},
		{"bad goal", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "", allowedRoles, nil, nil, "", "", "on", 0)},
		{"too many presets", startdefaults.ValidateRuleFields("r", true, nil, allowedSup, "", allowedRoles, nil, nil, "", "", "", startdefaults.MaxPresets+1)},
		{"empty preset name", startdefaults.ValidatePreset("r", 0, "   ", 1, 0)},
		{"nul preset name", startdefaults.ValidatePreset("r", 0, "a\x00b", 1, 0)},
		{"overlong preset name", startdefaults.ValidatePreset("r", 0, strings.Repeat("x", 65), 1, 0)},
		{"negative weight", startdefaults.ValidatePreset("r", 0, "deep", -1, 0)},
		{"overweight", startdefaults.ValidatePreset("r", 0, "deep", startdefaults.MaxWeight+1, 0)},
		{"negative priority", startdefaults.ValidatePreset("r", 0, "deep", 1, -1)},
		{"over-priority", startdefaults.ValidatePreset("r", 0, "deep", 1, startdefaults.MaxPriority+1)},
	} {
		if tc.err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}

	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	soon := now.Add(30 * time.Minute)
	past := now.Add(-time.Minute)
	late := now.Add(2 * time.Hour)
	if err := startdefaults.ValidateExpiry(nil, true, now); err != nil {
		t.Fatalf("owner without expiry failed: %v", err)
	}
	if err := startdefaults.ValidateExpiry(nil, false, now); err == nil {
		t.Fatal("extension without expiry accepted")
	}
	if err := startdefaults.ValidateExpiry(&past, true, now); err == nil {
		t.Fatal("past expiry accepted")
	}
	if err := startdefaults.ValidateExpiry(&late, false, now); err == nil {
		t.Fatal("extension expiry beyond limit accepted")
	}
	if err := startdefaults.ValidateExpiry(&late, true, now); err != nil {
		t.Fatalf("owner long expiry failed: %v", err)
	}
	if err := startdefaults.ValidateExpiry(&soon, false, now); err != nil {
		t.Fatalf("extension expiry within limit failed: %v", err)
	}
}

func TestMatchesDirectionProjectAndCombined(t *testing.T) {
	yes, no := true, false
	cases := []struct {
		name                     string
		sup                      []string
		role                     string
		ro                       *bool
		dirs, projs              []string
		fSup, fRole, fDir, fProj string
		fRO                      bool
		want                     bool
	}{
		{"empty rule matches anything", nil, "", nil, nil, nil, "main", "worker", "lead-a", "proj-a", false, true},
		{"direction matches", nil, "", nil, []string{"lead-a", "lead-b"}, nil, "leader", "worker", "lead-b", "", false, true},
		{"direction mismatch", nil, "", nil, []string{"lead-a"}, nil, "leader", "worker", "lead-b", "", false, false},
		{"direction empty fact fails", nil, "", nil, []string{"lead-a"}, nil, "main", "worker", "", "", false, false},
		{"project matches Unicode slug", nil, "", nil, nil, []string{"docs-site", "社群运营"}, "main", "worker", "", "社群运营", false, true},
		{"project mismatch", nil, "", nil, nil, []string{"docs-site"}, "main", "worker", "", "core-arch", false, false},
		{"direction AND project both required", nil, "", nil, []string{"lead-a"}, []string{"core-arch"}, "leader", "worker", "lead-a", "docs-site", false, false},
		{"direction AND project both match", nil, "", nil, []string{"lead-a"}, []string{"core-arch"}, "leader", "worker", "lead-a", "core-arch", false, true},
		{"combined with supervisor role readonly", []string{"leader"}, "worker", &no, []string{"lead-a"}, []string{"core-arch"}, "leader", "worker", "lead-a", "core-arch", false, true},
		{"readonly mismatch fails combined", []string{"leader"}, "worker", &yes, []string{"lead-a"}, []string{"core-arch"}, "leader", "worker", "lead-a", "core-arch", false, false},
	}
	for _, c := range cases {
		got := startdefaults.Matches(c.sup, c.role, c.ro, c.dirs, c.projs, c.fSup, c.fRole, c.fRO, c.fDir, c.fProj)
		if got != c.want {
			t.Errorf("%s: Matches = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestResolveDirectionAndProject(t *testing.T) {
	type todoRow struct{ project, supervisor, dirID string }
	type dirRow struct {
		ended   bool
		project string
	}
	todos := map[string]todoRow{
		"t_arch":      {supervisor: "lead-arch"},
		"t_override":  {project: "docs-site", supervisor: "lead-arch"},
		"t_xfer":      {supervisor: "conv1", dirID: "lead-arch"},
		"t_ended":     {supervisor: "lead-ended"},
		"t_fixture":   {supervisor: "lead-bare"},
		"t_tl":        {supervisor: "lead-docs"},
		"t_tl_worker": {supervisor: "leader:box:tl-1"},
		"t_dir_only":  {dirID: "lead-arch"},
		"t_dir_ended": {dirID: "lead-ended"},
	}
	dirs := map[string]dirRow{
		"lead-arch":  {project: "core-arch"},
		"lead-docs":  {project: "docs-site"},
		"lead-ended": {ended: true, project: "core-arch"},
	}
	leaders := map[string]bool{"lead-arch": true, "lead-docs": true, "lead-ended": true, "lead-bare": true}

	run := func(taskProject string, todoIDs []string, fallback string) (string, string) {
		return startdefaults.ResolveDirectionAndProject(
			taskProject,
			todoIDs,
			func(id string) (string, string, string, bool) {
				row, ok := todos[id]
				return row.project, row.supervisor, row.dirID, ok
			},
			func(id string) (string, string, bool) {
				row, ok := todos[id]
				if !ok {
					return "", "", false
				}
				d, exists := dirs[row.supervisor]
				if !exists || d.ended {
					return "", "", false
				}
				return row.supervisor, d.project, true
			},
			func(id string) bool { return strings.HasPrefix(todos[id].supervisor, "leader:") },
			func(id string) bool { return leaders[id] },
			func(id string) (bool, bool, string) {
				d, ok := dirs[id]
				return ok, d.ended, d.project
			},
			func() string { return fallback },
		)
	}

	cases := []struct {
		name     string
		taskProj string
		todoIDs  []string
		fallback string
		wantDir  string
		wantProj string
	}{
		{"inherits bound project", "", []string{"t_arch"}, "", "lead-arch", "core-arch"},
		{"explicit task project wins over todo and direction", "custom-proj", []string{"t_override"}, "", "lead-arch", "custom-proj"},
		{"explicit todo project wins over direction bound project", "", []string{"t_override"}, "", "lead-arch", "docs-site"},
		{"transferred todo to main loses direction", "", []string{"t_xfer"}, "lead-arch", "", ""},
		{"ended direction does not match", "", []string{"t_ended"}, "lead-ended", "", ""},
		{"leader without direction book row still matches", "", []string{"t_fixture"}, "", "lead-bare", ""},
		{"task leader worker inherits parent direction and project", "", []string{"t_tl_worker", "t_tl"}, "", "lead-docs", "docs-site"},
		{"todo direction ID without supervision", "", []string{"t_dir_only"}, "", "lead-arch", "core-arch"},
		{"ended todo direction ID ignored", "", []string{"t_dir_ended"}, "", "", ""},
		{"fallback used when no explicit supervisor", "", nil, "lead-arch", "lead-arch", "core-arch"},
		{"ended fallback ignored", "", nil, "lead-ended", "", ""},
	}
	for _, c := range cases {
		gotDir, gotProj := run(c.taskProj, c.todoIDs, c.fallback)
		if gotDir != c.wantDir || gotProj != c.wantProj {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", c.name, gotDir, gotProj, c.wantDir, c.wantProj)
		}
	}
}

func TestGoalSource(t *testing.T) {
	for _, c := range []struct {
		name         string
		ruleGoal     string
		ruled        bool
		agent        string
		resume       bool
		doneWhen     int
		goal, byDflt bool
	}{
		{"codex default", "", false, "codex", false, 2, true, true},
		{"codex, rule silent", "", true, "codex", false, 2, true, true},
		{"codex, no criteria", "", false, "codex", false, 0, false, false},
		{"codex resume", "", false, "codex", true, 2, false, false},
		{"codex resume, rule asks", startdefaults.GoalFromDoneWhen, true, "codex", true, 2, false, false},
		{"codex, rule off", startdefaults.GoalOff, true, "codex", false, 2, false, false},
		{"codex, rule asks", startdefaults.GoalFromDoneWhen, true, "codex", false, 2, true, false},
		{"codex, an unmatched rule's goal does not count", startdefaults.GoalOff, false, "codex", false, 2, true, true},
		{"claude, no rule", "", false, "claude", false, 2, false, false},
		{"claude, rule silent", "", true, "claude", false, 2, false, false},
		{"claude, rule asks", startdefaults.GoalFromDoneWhen, true, "claude", false, 2, true, false},
		{"claude resume, rule asks", startdefaults.GoalFromDoneWhen, true, "claude", true, 2, false, false},
		{"another agent, rule asks", startdefaults.GoalFromDoneWhen, true, "omp", false, 2, false, false},
	} {
		goal, byDefault := startdefaults.GoalSource(c.ruleGoal, c.ruled, c.agent, c.resume, c.doneWhen)
		if goal != c.goal || byDefault != c.byDflt {
			t.Errorf("%s: goal %v by default %v, want %v %v", c.name, goal, byDefault, c.goal, c.byDflt)
		}
	}
}

func TestDefaultGoalRefusedSource(t *testing.T) {
	for _, c := range []struct {
		source string
		want   bool
	}{
		{"zshrc", false},
		{"persona", false},
		{"", false},
		{"codex_app", true},
		{"claude_desktop", true},
		{proto.EnginePaseo, true},
		{proto.EngineCindy, true},
	} {
		if got := startdefaults.DefaultGoalRefusedSource(c.source); got != c.want {
			t.Errorf("DefaultGoalRefusedSource(%q) = %v, want %v", c.source, got, c.want)
		}
	}
}

func TestResolveAgyMode(t *testing.T) {
	if eff, reason := startdefaults.ResolveAgyMode("", false, "", "inbox", "agy", false, "", "", ""); eff != "" || reason != "" {
		t.Fatalf("empty mode: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("bogus", false, "", "inbox", "agy", false, "", "", ""); eff != "" || reason != startdefaults.AgyModeIgnoredInvalid {
		t.Fatalf("invalid mode: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("boost", true, "", "inbox", "agy", false, "", "", ""); eff != "" || reason != startdefaults.AgyModeIgnoredGuestSession {
		t.Fatalf("guest: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("boost", false, "inbox", "inbox", "agy", false, "", "", ""); eff != "" || reason != startdefaults.AgyModeIgnoredOriginInbox {
		t.Fatalf("inbox: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("boost", false, "", "inbox", "claude", false, "", "", ""); eff != "" || reason != startdefaults.AgyModeIgnoredNonAgy {
		t.Fatalf("non-agy: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("teamwork", false, "", "inbox", "agy", true, "", "", ""); eff != "" || reason != startdefaults.AgyModeIgnoredReadonly {
		t.Fatalf("readonly teamwork: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("teamwork", false, "", "inbox", "agy", false, "plan", "", ""); eff != "" || reason != startdefaults.AgyModeIgnoredReadonly {
		t.Fatalf("plan teamwork: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("teamwork", false, "", "inbox", "agy", false, "", "research", ""); eff != "" || reason != startdefaults.AgyModeIgnoredReadonly {
		t.Fatalf("research teamwork: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("teamwork", false, "", "inbox", "agy", false, "", "", "light"); eff != "" || reason != startdefaults.AgyModeIgnoredLightweight {
		t.Fatalf("light teamwork: %q %q", eff, reason)
	}
	if eff, reason := startdefaults.ResolveAgyMode("teamwork", false, "", "inbox", "agy", false, "", "execute", "heavy"); eff != "teamwork" || reason != "" {
		t.Fatalf("allowed teamwork: %q %q", eff, reason)
	}
}

type failingEntropy struct{}

func (failingEntropy) Read([]byte) (int, error) { return 0, errors.New("entropy unavailable") }

func TestRollWeightReadsTrustedEntropySource(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("a failing entropy source did not panic")
		}
	}()
	startdefaults.RollWeight(failingEntropy{}, 4)
}

func TestTopPriorityAndPickWeightedIndex(t *testing.T) {
	if got := startdefaults.TopPriorityIndices(nil); got != nil {
		t.Fatalf("empty TopPriorityIndices = %v", got)
	}
	if got := startdefaults.PickWeightedIndex(nil, nil, nil); got != -1 {
		t.Fatalf("empty PickWeightedIndex = %d", got)
	}
	if got := startdefaults.TopPriorityIndices([]int{1, 5, 3, 5}); !slices.Equal(got, []int{1, 3}) {
		t.Fatalf("TopPriorityIndices = %v, want [1 3]", got)
	}
	// Equal weights pick the first in the top priority group without rolling.
	rolled := false
	got := startdefaults.PickWeightedIndex(func(int) int { rolled = true; return 0 }, []int{1, 5, 5}, []int{10, 2, 2})
	if got != 1 || rolled {
		t.Fatalf("equal weights: got=%d rolled=%v", got, rolled)
	}
	// Different weights roll over the top priority group's weight sum only.
	if got := startdefaults.PickWeightedIndex(func(n int) int {
		if n != 4 {
			t.Fatalf("roll bound = %d, want 4", n)
		}
		return 0
	}, []int{5, 5, 1}, []int{1, 3, 40}); got != 0 {
		t.Fatalf("roll 0 = %d, want 0", got)
	}
	if got := startdefaults.PickWeightedIndex(func(int) int { return 3 }, []int{5, 5, 1}, []int{1, 3, 40}); got != 1 {
		t.Fatalf("roll 3 = %d, want 1", got)
	}
}

func TestDistinctStringsAndJSONHelpers(t *testing.T) {
	if got := startdefaults.DistinctStrings([]string{"a", "b", "a", "c", "b"}); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("DistinctStrings = %v", got)
	}
	if !startdefaults.RawJSONNull(json.RawMessage(" null \n")) || startdefaults.RawJSONNull(json.RawMessage("{}")) {
		t.Fatal("RawJSONNull mismatch")
	}
	var dst struct {
		A string `json:"a"`
	}
	if err := startdefaults.StrictJSON([]byte(`{"a":"ok"}`), &dst); err != nil || dst.A != "ok" {
		t.Fatalf("StrictJSON valid failed: %v %+v", err, dst)
	}
	if err := startdefaults.StrictJSON([]byte(`{"a":"ok","b":1}`), &dst); err == nil {
		t.Fatal("StrictJSON accepted unknown field")
	}
}
