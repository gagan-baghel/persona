package historyadapt

import (
	"errors"
	"time"

	driver "github.com/nwverse/persona/server/extensions/knowledge-history"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

// open adapts the host's opaque archive and plan handles. Every operation
// resolves against the same open archive, including the pre-import backup.
func open(a assistantwire.KBHistoryAssets, err error) (driver.Assets, error) {
	if err != nil {
		return nil, err
	}
	return archive{a}, nil
}

type archive struct{ assistantwire.KBHistoryAssets }
type plan struct{ assistantwire.KBHistoryPlan }

func (a archive) Backup(now time.Time) (string, error) { return backupKB(a.DataDir(), now) }
func (a archive) Selection() driver.Rules              { return a.KBHistoryAssets.Selection() }
func (a archive) LoadPlan(source string) (driver.Plan, bool, error) {
	p, ok, err := a.KBHistoryAssets.LoadPlan(source)
	if p == nil {
		return nil, ok, err
	}
	return plan{p}, ok, err
}
func (p plan) Approve(at time.Time) (driver.Rules, error) { return p.KBHistoryPlan.Approve(at) }

// catalog renders each request through the host's existing catalogs.
func catalog(l i18n.Lang) driver.Language { return language{l} }

type language struct{ lang i18n.Lang }

func (language) Has(key string) bool { return i18n.Has(key) }
func (l language) T(key string, args ...driver.Args) string {
	if len(args) == 0 {
		return i18n.T(l.lang, key)
	}
	return i18n.T(l.lang, key, i18n.Args(args[0]))
}

// result preserves wire errors and flags an interrupted connection even
// when the hub cannot tell whether the connector completed the request.
func result[T any](value T, err error) (T, error) {
	if errors.Is(err, rpc.ErrClosed) {
		err = errors.Join(err, driver.ErrConnectionClosed)
	}
	return value, err
}
