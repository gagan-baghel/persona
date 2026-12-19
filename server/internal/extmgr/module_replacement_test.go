//go:build !persona_core_only && !persona_without_cache_monitor && !persona_without_second_opinion

package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/builtinext"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/moduleswitch"
)

const secondAlias = "second-opinion"

// The switches under test are known client and built-in IDs even with no loaded modules.
type emptyModuleCatalog struct{}

func (emptyModuleCatalog) Loaded(string) bool    { return false }
func (emptyModuleCatalog) Skipped(string) string { return "" }
func (emptyModuleCatalog) OptIn() []string       { return nil }

func loadReplacementManager(t *testing.T, store *db.DB) *Manager {
	t.Helper()
	m := newTestManagerWithModules(t, moduleswitch.Set{})
	m.store, m.opts.Store = store, store
	m.opts.BuiltinModuleAliases = []string{monitorID, secondAlias}
	m.extensions = newExtensionsWith(m.cfg.dir, nil, m.logf, m)
	reg := extension.NewRegistry(t.TempDir(), store, nil, 0)
	m.extensions.reg = reg
	reg.Bootstraps = map[string]extension.BuiltinBootstrap{monitorID: db.BootstrapOptInBuiltin, secondAlias: db.BootstrapDefaultOnBuiltin}
	for _, p := range builtinext.StandardExtensions(moduleswitch.Set{}) {
		if slices.Contains(m.opts.BuiltinModuleAliases, p.Subcommand) {
			if err := m.addStandardBuiltin(reg, p); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := reg.Load(t.Context()); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestModuleReplacementPostgres(t *testing.T) {
	const mixed = `{"disabled":["glasses"],"enabled":["cache-monitor"]}`
	for _, scenario := range []string{
		"commit", "second enable refused", "second write failed", "unchanged alias moved",
		"alias damaged", "alias switched back", "concurrent ordinary edit", "split stores", "single switch host",
	} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			store := isolatedExtensionStore(t)
			lease, err := store.AcquireManagerWriterLease(ctx, "replacement", time.Minute)
			if err != nil || lease == nil {
				t.Fatalf("lease: %v", err)
			}
			store.SetWriterLease(lease)
			if err := store.PutSetting(ctx, db.ModulesSettingKey, db.ModuleSwitch{Disabled: []string{secondAlias}}); err != nil {
				t.Fatal(err)
			}
			m := loadReplacementManager(t, store)
			reg := m.extensions.reg
			published := 0
			changes := settings.NewModuleChanges(func(context.Context, settings.ModuleSwitch) error {
				published++
				return nil
			})
			if scenario == "single switch host" {
				changes.BindAliases(struct{ settings.ModuleAliases }{m})
			} else {
				changes.BindAliases(m)
			}
			const before = `{"disabled":["cache-monitor","second-opinion"]}`
			check := func(want string) {
				t.Helper()
				if got, err := changes.JSON(ctx, store); err != nil || got != want {
					t.Errorf("switch %s, want %s: %v", got, want, err)
				}
			}
			check(before)
			request := mixed
			if scenario == "unchanged alias moved" {
				request = `{"disabled":["glasses","second-opinion"],"enabled":["cache-monitor"]}`
			}
			proposal, err := changes.Prepare(ctx, store, emptyModuleCatalog{}, json.RawMessage(request))
			if err != nil {
				t.Fatal(err)
			}
			target := store
			want := before
			var wantErr error
			switch scenario {
			case "commit":
				want = mixed
			case "second enable refused":
				wantErr = errors.New("runtime unavailable")
				reg.CanEnable = func(_ context.Context, row extension.Record, _ *extension.Manifest) error {
					if row.ID == secondAlias {
						check(before)
						return wantErr
					}
					return nil
				}
			case "second write failed":
				err = store.Transaction(ctx, func(tx pgx.Tx) error {
					_, err := tx.Exec(ctx, `CREATE FUNCTION fail_second() RETURNS trigger LANGUAGE plpgsql AS $$
						BEGIN
							IF NEW.id='second-opinion' AND NEW.enabled AND (SELECT enabled FROM plugins WHERE id='cache-monitor') THEN
								RAISE EXCEPTION 'second alias write';
							END IF;
							RETURN NEW;
						END $$;
						CREATE TRIGGER fail_second BEFORE UPDATE ON plugins FOR EACH ROW EXECUTE FUNCTION fail_second()`)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
			case "unchanged alias moved":
				// A different writer changes the row without changing the switch seen by this registry.
				err = store.Transaction(ctx, func(tx pgx.Tx) error {
					_, err := tx.Exec(ctx, `UPDATE plugins SET updated_at=updated_at+interval '1 second' WHERE id=$1`, secondAlias)
					return err
				})
				if err != nil {
					t.Fatal(err)
				}
				wantErr = approval.ErrStale
			case "alias damaged":
				reg.GetExact(secondAlias).Problem = "installation unavailable"
				if _, err := changes.Prepare(ctx, store, emptyModuleCatalog{}, json.RawMessage(request)); !errors.Is(err, extension.ErrIdentity) {
					t.Fatalf("prepared an incomplete approval: %v", err)
				}
				wantErr = extension.ErrIdentity
			case "alias switched back":
				for _, on := range []bool{true, false} {
					if err := reg.SetEnabled(ctx, secondAlias, on, "owner"); err != nil {
						t.Fatal(err)
					}
				}
				wantErr = approval.ErrStale
			case "concurrent ordinary edit":
				// Let a different writer commit between the approval recheck and the row lock.
				reached, edited := make(chan struct{}), make(chan error, 1)
				reg.CanEnable = func(_ context.Context, row extension.Record, _ *extension.Manifest) error {
					if row.ID == secondAlias {
						close(reached)
						return <-edited
					}
					return nil
				}
				go func() {
					select {
					case <-reached:
						edited <- store.PutSetting(ctx, db.ModulesSettingKey, db.ModuleSwitch{Disabled: []string{secondAlias}, Enabled: []string{"personal-todos"}})
					case <-ctx.Done():
					}
				}()
				want = `{"disabled":["cache-monitor","second-opinion"],"enabled":["personal-todos"]}`
				wantErr = approval.ErrStale
			case "split stores":
				other := isolatedExtensionStore(t)
				if err := other.PutSetting(ctx, db.ModulesSettingKey, db.ModuleSwitch{Disabled: []string{secondAlias}}); err != nil {
					t.Fatal(err)
				}
				target = other
				wantErr = settings.ErrModuleSwitchUnavailable
			case "single switch host":
				wantErr = settings.ErrModuleSwitchUnavailable
			}
			_, epoch := reg.SnapshotExactWithSettingsEpoch(monitorID)
			var notified []string
			reg.OnChange = func(c extension.Change) {
				notified = append(notified, c.ID)
				check(mixed)
			}
			err = changes.Replace(ctx, target, proposal)
			if scenario == "alias damaged" {
				// The next projection should recover without restarting.
				reg.GetExact(secondAlias).Problem = ""
			}
			if scenario == "second write failed" {
				if err == nil || !strings.Contains(err.Error(), "second alias write") {
					t.Fatalf("fault was not reached: %v", err)
				}
			} else if !errors.Is(err, wantErr) {
				t.Errorf("replace: %v, want %v", err, wantErr)
			}
			if scenario == "commit" {
				if published != 1 || !slices.Equal(notified, []string{monitorID, secondAlias}) {
					t.Errorf("publish %d, aliases %v", published, notified)
				}
			} else if published != 0 || len(notified) != 0 || reg.SettingsMoved(monitorID, epoch) {
				t.Errorf("published failed change: %d, %v", published, notified)
			}
			if scenario == "split stores" {
				if saved, err := settings.ReadModuleSwitch(ctx, target); err != nil || !slices.Equal(saved.Disabled, []string{secondAlias}) {
					t.Fatalf("wrote to other store: %+v, %v", saved, err)
				}
			}
			check(want)
			changes.BindAliases(loadReplacementManager(t, store))
			check(want)
		})
	}
}
