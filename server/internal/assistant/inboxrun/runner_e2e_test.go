package inboxrun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

type memKV struct{ m map[string]any }

func (k *memKV) Setting(_ context.Context, key string, out any) (bool, error) {
	v, ok := k.m[key]
	if !ok {
		return false, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(b, out)
}

func (k *memKV) PutSetting(_ context.Context, key string, v any) error {
	k.m[key] = v
	return nil
}

type fakeRunHost struct {
	kv      KV
	rounds  []assistantwire.InboxRound
	exists  map[string]bool
	doneIDs []string
}

func (h *fakeRunHost) Store() KV { return h.kv }
func (h *fakeRunHost) Logf(string, ...any) {
}
func (h *fakeRunHost) ApplyRound(_ context.Context, r assistantwire.InboxRound) error {
	h.rounds = append(h.rounds, r)
	return nil
}
func (h *fakeRunHost) Exists(source, thread, last string) bool {
	return h.exists[ConnectorItemID(source, thread, last)]
}
func (h *fakeRunHost) Done(_ context.Context, id string) error {
	h.doneIDs = append(h.doneIDs, id)
	return nil
}

func writeExec(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestRunSourceMatchesRuleOnInboxSourceID locks the contract that rules match
// the fixed Inbox source "command" (what items are filed under), not the
// per-registration source id. An E2E on the live hub caught the mismatch.
func TestRunSourceMatchesRuleOnInboxSourceID(t *testing.T) {
	srcPath := writeExec(t, "src.sh", `printf '%s\n' '{"key":"k1","title":"[DONE] t","tags":[{"key":"repo","value":"o/r"}]}'`)
	scriptPath := writeExec(t, "verdict.sh", `echo '{"action":"done"}'`)
	host := &fakeRunHost{kv: &memKV{m: map[string]any{}}, exists: map[string]bool{}}
	r := NewRunner(host)
	cfg := Config{Enabled: true,
		Sources: []CommandSource{{ID: "src-cfg-id", Name: "n", Enabled: true, Command: srcPath,
			IntervalSeconds: 60, TimeoutSeconds: 10, Format: FormatJSONL, Tier: TierAction}},
		Scripts: []Script{{ID: "sc1", Enabled: true, Path: scriptPath, TimeoutSeconds: 10}},
		// Rule uses the documented Inbox source constant, not "src-cfg-id".
		Rules: []Rule{{ID: "r1", Source: SourceID, Tag: "repo", Value: "o/r", ScriptID: "sc1"}}}
	r.RunSource(context.Background(), cfg, cfg.Sources[0])
	if len(host.doneIDs) != 1 {
		t.Fatalf("rule on source=%q must fire the script and archive; done=%v rounds=%d", SourceID, host.doneIDs, len(host.rounds))
	}
	// ToThings builds the stable thread from the per-registration source id;
	// the item id prefix is the fixed Inbox source "command".
	wantID := ConnectorItemID(SourceID, ThreadFor("src-cfg-id", "k1"), "k1")
	if got := host.doneIDs[0]; got != wantID {
		t.Fatalf("unexpected item id %q want %q", got, wantID)
	}
}

// TestApplyRoundDropsStaticTierForExistingMoves guards the re-poll overwrite:
// a later source poll must not re-send the static action tier for a record the
// run-script already moved (e.g. action -> fyi). New moves keep the tier so
// first creation skips the model.
func TestApplyRoundDropsStaticTierForExistingMoves(t *testing.T) {
	host := &fakeRunHost{kv: &memKV{m: map[string]any{}}, exists: map[string]bool{}}
	r := NewRunner(host)
	existing := connectorwire.InboxThing{Thread: "t-exist", Last: "k-exist", Tier: connectorwire.TierAction, Why: "static"}
	fresh := connectorwire.InboxThing{Thread: "t-new", Last: "k-new", Tier: connectorwire.TierAction, Why: "static"}
	host.exists[ConnectorItemID(SourceID, existing.Thread, existing.Last)] = true

	if _, err := r.applyRound(context.Background(), SourceID, "n", []connectorwire.InboxThing{existing, fresh}); err != nil {
		t.Fatal(err)
	}
	things := host.rounds[0].Sources[0].Things
	if things[0].Tier != "" || things[0].Why != "" {
		t.Fatalf("existing move must lose static tier/why, got tier=%q why=%q", things[0].Tier, things[0].Why)
	}
	if things[1].Tier != connectorwire.TierAction || things[1].Why != "static" {
		t.Fatalf("new move must keep static tier/why, got tier=%q why=%q", things[1].Tier, things[1].Why)
	}
}
