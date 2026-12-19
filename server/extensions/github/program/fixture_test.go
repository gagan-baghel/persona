package program

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
)

// Exercise the real checkpoint and request paths without starting a
// background poll. These tests drive each page and retry explicitly.
func testConnector(t *testing.T, api string) *connector {
	t.Helper()
	c, _ := testSession(t, api)
	c.loaded = true
	c.acct = gh.NewAccount(gh.DefaultSource(""))
	c.acct.Replace(oldToken)
	c.acct.Adopt(c.acct.Generation(), "example-user", "github.com")
	c.status = wire.ConnectorStatus{State: wire.ConnectorStateOk, Account: "example-user"}
	return c
}

func testSession(t *testing.T, api string) (*connector, *exttest.Host) {
	t.Helper()
	c := &connector{}
	p := c.program()
	h := exttest.Start(t, p.Manifest, exttest.Serve(t, p))
	c.api = api
	return c, h
}

const oldToken = "synthetic-token"

func checkLogin(t *testing.T, c *connector) {
	t.Helper()
	// Discard the seeded identity before the fixture's first /user call.
	if c.saved.Account == nil {
		c.acct = gh.NewAccount(gh.DefaultSource(""))
		c.acct.Replace(oldToken)
	}
	if _, err := c.identify(t.Context(), c.current()); err != nil {
		t.Fatal(err)
	}
}

func mediaText(t *testing.T, m wire.ConnectorMedia) string {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(m.Data)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	maxDetails       = gh.DefaultMaxDetails
	ciRecheck        = gh.DefaultCIRecheck
	archiveListPages = gh.ArchiveListPages
	archiveForget    = gh.ArchiveForget
)

func (c *connector) poller() *gh.Poller {
	return c.newPoller(maxDetails, ciRecheck)
}

func setOptions(c *connector, raw json.RawMessage) error {
	_, err := c.setOptions(context.Background(), wire.ConnectorOptionsParams{Options: raw})
	return err
}

func archiveChanges(c *connector, ctx context.Context, cursor string, limit int) ([]gh.ArchiveBatch, string, bool, error) {
	ctx, _ = c.inbox.Bind(ctx)
	return gh.NewArchive(c.read, c.ratesLow, c.searchQuotaLow, archiveListPages, archiveForget).Changes(ctx, cursor, limit, c.current().Login())
}

type archiveCursor = gh.ArchiveCursor

const archiveSearchWindow = gh.ArchiveSearchWindow
