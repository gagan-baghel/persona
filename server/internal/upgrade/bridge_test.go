package upgrade

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestHubBridgeRecommendation(t *testing.T) {
	p, err := ParseHubPolicy([]byte(`{"format":1,"hub_from_generation":3}`))
	if err != nil {
		t.Fatal(err)
	}
	s := p.NewSnapshot(10, 1)
	s.RequireDatabaseStartup(db.HubMigrationTrack(), 4, db.MigrationCompatibilitySnapshot{Generation: 1, LatestMigration: 419})
	for _, tc := range []struct {
		name, version, want string
	}{
		{"stable", "v1.2.3", "v1.2.3"},
		{"unspecified", "", ""},
		{"diagnostic", "preflight error", ""},
		{"unreleased", "v1.2.3-beta", ""},
		{"oversize", strings.Repeat("1", 40) + ".2.3", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "candidate")
			response := candidateResponse{Format: 1, Checks: []proto.HubUpgradeCheck{}, CheckedDatabaseWrites: true, BridgeVersion: tc.version}
			raw, err := json.Marshal(response)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(bin, fmt.Appendf(nil, "#!/bin/sh\necho '%s'\n", raw), 0700); err != nil {
				t.Fatal(err)
			}
			_, err = RunHubPreflight(t.Context(), bin, p, s)
			if hint := BridgeRecommendation(err); hint == nil || *hint != tc.want {
				t.Fatalf("missing or unsafe bridge recommendation %v, error %v", hint, err)
			}
		})
	}
}

func TestHubBridgeMessages(t *testing.T) {
	const version = "v1.2.3"
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		t.Run(string(lang), func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "i18n", "locales", string(lang), "hub-selfupdate.json"))
			if err != nil {
				t.Fatal(err)
			}
			var catalog map[string]string
			if err := json.Unmarshal(raw, &catalog); err != nil {
				t.Fatal(err)
			}
			for key, recommendation := range map[string]string{"upgrade_bridge": "", "upgrade_bridge_version": version} {
				text := i18n.Localize(BridgeMessage(recommendation), lang)
				if text == "" || text != strings.ReplaceAll(catalog[key], "{version}", recommendation) ||
					strings.Count(text, version) != strings.Count(catalog[key], "{version}") ||
					(recommendation != "" && strings.Count(text, version) != 1) {
					t.Errorf("%s did not render the recommended version: %q", key, text)
				}
				for _, word := range []string{"generation", "cutoff", "preflight", "postgres", "database", "{", "}", "代际", "数据库", "预检", "世代", "データベース", "事前チェック"} {
					if strings.Contains(strings.ToLower(text), word) {
						t.Errorf("technical detail %q in %q", word, text)
					}
				}
			}
		})
	}
}

func TestBridgeNeverMasksDatabaseOrProtocolFailure(t *testing.T) {
	p, err := ParseHubPolicy([]byte(`{"format":1,"hub_from_generation":3}`))
	if err != nil {
		t.Fatal(err)
	}
	block := appendDatabaseBlock(nil, proto.HubUpgradeAffectedManagerDatabase)[0]
	unknown := block
	unknown.Code = "unknown"
	for _, tc := range []struct {
		name                   string
		live                   int64
		checks                 []proto.HubUpgradeCheck
		writeProof, chainProof bool
		wantBlock              bool
	}{
		{"legacy bridge alongside database block", 1, []proto.HubUpgradeCheck{block}, true, false, true},
		{"invalid finding after database block", 1, []proto.HubUpgradeCheck{block, unknown}, true, false, false},
		{"missing write proof", 1, []proto.HubUpgradeCheck{block}, false, false, false},
		{"unsolicited bridge for single hop", 3, []proto.HubUpgradeCheck{}, true, false, false},
		{"bridge contradicts proof", 1, []proto.HubUpgradeCheck{}, true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := p.NewSnapshot(10, proto.Protocol)
			s.RequireDatabaseStartup(db.HubMigrationTrack(), 4, db.MigrationCompatibilitySnapshot{Generation: tc.live, LatestMigration: 419})
			s.RequireDatabaseStartup(db.ManagerMigrationTrack(), 1, db.MigrationCompatibilitySnapshot{Generation: 1, LatestMigration: 419})
			raw, err := json.Marshal(candidateResponse{Format: 1, Checks: tc.checks, CheckedDatabaseWrites: tc.writeProof, CheckedChain: tc.chainProof, BridgeVersion: "v1.2.3"})
			if err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(t.TempDir(), "candidate")
			if err := os.WriteFile(bin, fmt.Appendf(nil, "#!/bin/sh\necho '%s'\n", raw), 0700); err != nil {
				t.Fatal(err)
			}
			got, err := RunHubPreflight(t.Context(), bin, p, s)
			if BridgeRecommendation(err) != nil || (err == nil) != tc.wantBlock || tc.wantBlock && !reflect.DeepEqual(got, tc.checks) {
				t.Fatalf("checks=%+v, err=%v", got, err)
			}
		})
	}
}

func TestBridgeMustAdvanceTheRunningHub(t *testing.T) {
	for _, tc := range []struct{ version, want string }{
		{"v1.2.4", "v1.2.4"}, {"v1.2.3", ""}, {"1.2.3", ""}, {"v1.2.2", ""},
	} {
		if got := BridgeRecommendation(bridgeAfter("v1.2.3", tc.version)); got == nil || *got != tc.want {
			t.Fatalf("recommendation for %q: %v", tc.version, got)
		}
	}
}
