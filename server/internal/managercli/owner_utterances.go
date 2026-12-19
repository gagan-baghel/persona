package managercli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/ownerwords"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
)

// ownerUtterances is `assistant owner-utterances backfill|triage|correct …` (ownerwords.Command,
// docs/assistant/owner-utterances.md) on the built-in manager's database, found as the other assistant commands find
// it, and opened read-only for a dry run; the commands that write through the running manager reach it through the hub
// on this machine (localHub).
func ownerUtterances(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return ownerwords.Command(ctx, args, stdout, stderr, func(ctx context.Context, dryRun bool) (ownerwords.BackfillStore, func(), error) {
		url, err := assistant.BuiltinDatabaseURL()
		if err != nil {
			return nil, nil, err
		}
		var d *db.DB
		if dryRun {
			d, err = db.AttachReadOnly(ctx, url, db.ManagerSet)
		} else {
			d, err = db.Attach(ctx, url, db.ManagerSet)
		}
		if err != nil {
			return nil, nil, fmt.Errorf("the built-in manager's database %s: %w", db.DatabaseName(url), err)
		}
		return d, d.Close, nil
	}, localHub)
}

// localHubTimeout bounds one call to the hub (the window run goes on in the manager; the command only starts it and
// asks how it goes); localHubAnswerMax how much of an answer it reads.
const (
	localHubTimeout   = time.Minute
	localHubAnswerMax = 64 << 20
)

// localHub calls the hub on this machine from loopback with hub.json's token (managerconf.CLIHubURL, CLIDial), as the
// hub's own commands on its machine do (`hub admin`, `extension`): it is the owner's own credential, so the hub relays
// the call to the manager as a full device's.
func localHub(ctx context.Context, method, path string, body []byte) (int, []byte, error) {
	dir := identity.HomeDir()
	raw, err := os.ReadFile(filepath.Join(dir, "hub.json"))
	if err != nil {
		return 0, nil, fmt.Errorf("no hub on this machine (%s): %w", dir, err)
	}
	var cfg struct {
		Listen string `json:"listen"`
		Token  string `json:"token"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return 0, nil, fmt.Errorf("hub.json: %w", err)
	}
	if v := identity.Getenv("PERSONA_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if cfg.Token == "" {
		return 0, nil, errors.New("hub.json has no token")
	}
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, managerconf.CLIHubURL(cfg.Listen)+path, r)
	if err != nil {
		return 0, nil, err
	}
	req.Header = managerconf.CLIHubHeaders(req.URL.Path, cfg.Token)
	req.Header.Set("Accept-Language", string(i18n.Terminal().Or(i18n.En)))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	transport := &http.Transport{Proxy: nil, DialContext: managerconf.CLIDial}
	defer transport.CloseIdleConnections()
	client := &http.Client{Timeout: localHubTimeout, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		if _, refused := errors.AsType[*net.OpError](err); refused {
			return 0, nil, errors.New("the hub on this machine does not answer: is it running?")
		}
		return 0, nil, err
	}
	defer res.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(res.Body, localHubAnswerMax))
	return res.StatusCode, answer, err
}
