package updateprogram

// Triggered property tests for the moved self-update rules (Phase 4 Hub Stage 2 U1): service-path normalization,
// systemd verdict parsing, topology reason mapping, version/timestamp projection and candidate identity. Oracles
// are written from the stated contracts rather than copied from the implementation.

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/update"
	"pgregory.net/rapid"
)

// ---------- ExecProgram / HomePath ----------

func TestRapidExecProgramAbsoluteContract(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		home := rapid.StringMatching(`/home/[a-z]{1,8}`).Draw(t, "home")
		word := rapid.SampledFrom([]string{
			"/opt/bin/personad", "/usr/lib/systemd/x", "/opt/%%/bin/x", "/bin/$$",
		}).Draw(t, "word")
		value := rapid.SampledFrom([]string{
			word, "  -@:+!" + word, `" ` + word + ` "`,
		}).Draw(t, "value")

		got := ExecProgram(value, home)
		if got != "" && !strings.HasPrefix(got, "/") {
			t.Fatalf("ExecProgram(%q) = %q, must be absolute or empty", value, got)
		}
		if strings.Contains(got, "%h") || strings.Contains(got, "%%") {
			t.Fatalf("ExecProgram(%q) = %q left a specifier unexpanded", value, got)
		}
	})
}

func TestRapidHomePathTildeContract(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		home := rapid.StringMatching(`/home/[a-z]{1,8}`).Draw(t, "home")
		raw := rapid.SampledFrom([]string{"~", "~/bin/personad", "/usr/bin/personad", "~other/bin/x", ""}).Draw(t, "raw")
		got := HomePath(raw, home)
		switch {
		case raw == "~":
			if got != home {
				t.Fatalf("HomePath(~) = %q, want %q", got, home)
			}
		case strings.HasPrefix(raw, "~/"):
			if !strings.HasPrefix(got, home+"/") || !strings.Contains(got, raw[1:]) {
				t.Fatalf("HomePath(%q) = %q, want under %q retaining suffix", raw, got, home)
			}
		default:
			if got != raw {
				t.Fatalf("HomePath(%q) = %q, want unchanged", raw, got)
			}
		}
	})
}

// ---------- UnitOn verdict ----------

func TestRapidUnitOnKnownStates(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		fileState := rapid.SampledFrom([]string{"", "enabled", "disabled", "static", "masked", "generated", "transient", "alias"}).Draw(t, "file")
		active := rapid.SampledFrom([]string{"", "active", "inactive", "activating", "failed", "reloading", "deactivating"}).Draw(t, "active")
		show := "UnitFileState=" + fileState + "\nActiveState=" + active + "\n"
		on, known := UnitOn(show)
		// The two keys are always present (even with empty values), so systemd answered.
		if !known {
			t.Fatal("parsed properties mean known")
		}
		wantOn := false
		switch fileState {
		case "enabled", "enabled-runtime", "static", "alias", "indirect", "generated", "transient":
			wantOn = true
		}
		switch active {
		case "active", "activating", "reloading", "refreshing", "deactivating":
			wantOn = true
		}
		if on != wantOn {
			t.Fatalf("UnitOn(%q) = (%v,%v), want on=%v", show, on, known, wantOn)
		}
	})
}

// ---------- Topology reason mapping ----------

func TestRapidTopologyFindingClosedVocabulary(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		reason := rapid.SampledFrom([]string{
			"upgrade_split_database", "upgrade_restart_edge", "upgrade_split_node",
			"upgrade_install_pg_dump", "upgrade_restore_permission", "upgrade_backup_space",
			"upgrade_database", "upgrade_controlled_runner", "upgrade_unknown_reason",
		}).Draw(t, "reason")
		f := TopologyFinding(reason)
		if !f.Code.Valid() || !f.NextStep.Valid() || !f.Category.Valid() || !f.Severity.Valid() {
			t.Fatalf("TopologyFinding(%q) produced invalid vocabulary: %+v", reason, f)
		}
		if f.Severity != proto.HubUpgradeSeverityBlocking || len(f.Affected) != 1 || !f.Affected[0].Valid() {
			t.Fatalf("TopologyFinding(%q) must be one blocking valid target", reason)
		}
		if again := TopologyFinding(reason); again.Code != f.Code || again.NextStep != f.NextStep {
			t.Fatalf("TopologyFinding(%q) is not deterministic", reason)
		}
	})
}

func TestRapidCheckControlledTopologyShortCircuit(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		matches := rapid.Bool().Draw(t, "matches")
		called := make([]*bool, 6)
		mk := func(i int, v bool) func() bool {
			c := false
			called[i] = &c
			return func() bool { c = true; return v }
		}
		probes := TopologyProbes{
			Split: mk(0, true), Edge: mk(1, true), Exclusive: mk(2, true),
			Dump: mk(3, true), Restore: mk(4, true), Space: mk(5, true),
		}
		got := CheckControlledTopology(matches, probes)
		if !matches {
			if got != "" {
				t.Fatalf("non-matching transition blocked with %q", got)
			}
			for _, c := range called {
				if *c {
					t.Fatal("probes ran for a non-matching transition")
				}
			}
			return
		}
		if got != "" {
			t.Fatalf("all probes pass but reason = %q", got)
		}
		for _, c := range called {
			if !*c {
				t.Fatal("matching all-pass run must evaluate every probe")
			}
		}
	})
}

// ---------- Version / timestamp projection ----------

func TestRapidPublicUpdateVersionAllowlist(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		valid := rapid.SampledFrom([]string{
			"1.2.3", "v1.2.3", "1.2", "1", "1.2.3-rc.1", "1.2.3+build.5",
			"dev", "abcdef1234", "abcdef1234567", "dev-dirty",
			"web-dev-abcdef123456-202612191200", "latest",
		}).Draw(t, "valid")
		if got := PublicUpdateVersion(valid); got != valid {
			t.Fatalf("known-good version %q rejected/projected to %q", valid, got)
		}
		bad := rapid.SampledFrom([]string{
			"", " 1.2.3", "1.2.3;rm -rf", "../etc/passwd", "v" + strings.Repeat("9", 200),
			"1.2.3\n", "http://evil/x", "1.2.3\x00",
		}).Draw(t, "bad")
		if got := PublicUpdateVersion(bad); got != "" {
			t.Fatalf("unsafe version %q projected to %q", bad, got)
		}
	})
}

func TestRapidPublicUpdateTimestampCanonicalizes(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sec := rapid.Int64Range(0, 253402300799).Draw(t, "sec")
		ts := time.Unix(sec, 0).UTC().Format(time.RFC3339)
		if got := PublicUpdateTimestamp(ts); got != ts {
			t.Fatalf("timestamp %q canonicalized to %q", ts, got)
		}
		if PublicUpdateTimestamp("not-a-time") != "" {
			t.Fatal("garbage timestamp must project empty")
		}
	})
}

// ---------- SameCandidate identity ----------

func TestRapidSameCandidateNilContract(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		if SameCandidate(nil, nil) {
			t.Fatal("two nil candidates are not a selected candidate pair")
		}
		other := &update.Published{Manifest: &update.Manifest{Version: "1.0.0", Build: 1}}
		if SameCandidate(nil, other) || SameCandidate(other, nil) {
			t.Fatal("nil candidate compared equal to a real one")
		}
	})
}

func TestRapidSameCandidateManifestChanges(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		version := rapid.SampledFrom([]string{"1.0.0", "1.0.1", "2.0.0"}).Draw(t, "version")
		build := rapid.Int64Range(1, 10).Draw(t, "build")
		base := &update.Published{Manifest: &update.Manifest{Version: version, Build: build}}
		// An exact copy is the same selection.
		copy := &update.Published{Manifest: &update.Manifest{Version: version, Build: build}}
		if !SameCandidate(base, copy) {
			t.Fatal("identical manifests must be the same candidate")
		}
		// Changing either identity field breaks equality.
		changed := &update.Published{Manifest: &update.Manifest{Version: version + "-x", Build: build}}
		if SameCandidate(base, changed) {
			t.Fatal("version change must make candidates differ")
		}
		changedBuild := &update.Published{Manifest: &update.Manifest{Version: version, Build: build + 1}}
		if SameCandidate(base, changedBuild) {
			t.Fatal("build change must make candidates differ")
		}
	})
}
