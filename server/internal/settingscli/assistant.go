package settingscli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
)

const assistantPath = "/api/v1/assistant"
const profileLimit = 16 << 20

// ErrProtected distinguishes policy refusals from usage and transport errors.
var ErrProtected = errors.New("protected setting: read-only in this command")

func assistantSettings(ctx context.Context, args []string, out io.Writer) (result error) {
	usage := clitext.Named(`usage: personad settings ls [query] [--labs] [--bool-only]
       personad settings labs
       personad settings get <key>
       personad settings set <key> <value> [--apply]
       personad settings enable|disable|unset <key> [--apply]
       personad settings fonts -h
Assistant commands accept --json and default to the local hub. Use --hub URL --token-file PATH for another hub.
Changes are previews unless you pass --apply. Protected settings are read-only (exit 3).`)
	bad := clitext.UsageError(usage)
	if len(args) == 0 {
		return bad
	}
	op := args[0]
	write := op == "set" || op == "enable" || op == "disable" || op == "unset"
	f := flag.NewFlagSet(op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	hub := f.String("hub", "", "")
	file := f.String("token-file", "", "")
	machine := f.Bool("json", false, "")
	var apply, labs, boolean bool
	if write {
		f.BoolVar(&apply, "apply", false, "")
	}
	if op == "ls" {
		f.BoolVar(&labs, "labs", false, "")
		f.BoolVar(&boolean, "bool-only", false, "")
	}
	// Accept flags on either side of a positional key or value.
	var pos, literal []string
	rest := args[1:]
	if i := slices.Index(rest, "--"); i >= 0 {
		literal, rest = rest[i+1:], rest[:i]
	}
	for len(rest) > 0 {
		arg := rest[0]
		negative := len(arg) > 1 && arg[1] >= '0' && arg[1] <= '9'
		if !strings.HasPrefix(arg, "-") || arg == "-" || negative {
			pos = append(pos, rest[0])
			rest = rest[1:]
			continue
		}
		if err := f.Parse(rest); errors.Is(err, flag.ErrHelp) {
			_, err = fmt.Fprintln(out, usage)
			return err
		} else if err != nil {
			return bad
		}
		rest = f.Args()
	}
	pos = append(pos, literal...)
	if *machine {
		defer func() {
			if result != nil {
				_ = json.NewEncoder(out).Encode(map[string]string{"error": result.Error()})
			}
		}()
	}
	if clitext.IsHelpArg(op) {
		_, err := fmt.Fprintln(out, usage)
		return err
	}
	switch op {
	case "ls":
		if len(pos) > 1 {
			return bad
		}
	case "labs":
		if len(pos) != 0 {
			return bad
		}
	case "get", "enable", "disable", "unset":
		if len(pos) != 1 {
			return bad
		}
	case "set":
		if len(pos) != 2 {
			return bad
		}
	default:
		return bad
	}
	var key string
	if len(pos) > 0 {
		key = strings.ToLower(strings.TrimSpace(pos[0]))
		if op != "ls" {
			if prefix, id, ok := strings.Cut(key, "."); ok && (prefix == "assistant" || prefix == "labs") {
				key = strings.TrimSpace(id)
			}
			if key == "" {
				return bad
			}
		}
	}
	if write && protected(key) {
		return ErrProtected
	}
	client, err := settingsClient(*hub, *file)
	if err != nil {
		return err
	}
	data, err := readSettings(ctx, client)
	if err != nil {
		return err
	}
	if op == "ls" || op == "labs" {
		return listSettings(out, data, key, op == "labs", labs, boolean, *machine)
	}
	before, ok := data[key]
	if !ok {
		return errors.New("unknown setting, check settings ls")
	}
	if op == "get" {
		return showSetting(out, key, before, *machine)
	}
	raw := map[string]string{"enable": "true", "disable": "false", "unset": "unset"}[op]
	if op == "set" {
		raw = pos[1]
	}
	after, err := settingValue(key, before, op, raw)
	if err != nil {
		return err
	}
	payload := map[string]any{key: after}
	switch labGroup(key) {
	case "UI":
		payload["expected_ui_labs"] = map[string]any{key: before}
	case "Assistant", "Visual answers":
		payload["expected_"+key] = before
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if apply {
		manager, _ := data["manager"].(string)
		if err := applySetting(ctx, client, manager, key, body, after); err != nil {
			return err
		}
	}
	if *machine {
		return json.NewEncoder(out).Encode(map[string]any{"key": key, "before": before, "after": after, "payload": payload, "applied": apply})
	}
	state := "preview"
	if apply {
		state = "applied"
	}
	_, err = fmt.Fprintf(out, "%s %s: %s -> %s\n%s\n", state, clitext.Inert(key), encoded(before), encoded(after), body)
	return err
}

func applySetting(ctx context.Context, client *hubclient.Client, manager, key string, body []byte, after any) error {
	if manager == "" {
		manager = assistantwire.AssistantID
	}
	client = client.WithManager(manager)
	var reply json.RawMessage
	if err := client.PutJSON(ctx, assistantPath, body, profileLimit, &reply); err != nil {
		var status *hubclient.HTTPError
		if errors.As(err, &status) && status.Status == http.StatusConflict {
			return errors.New("HTTP 409 conflict: read the setting again before retrying")
		}
		return err
	}
	saved, err := readSettings(ctx, client)
	if err != nil {
		return fmt.Errorf("write succeeded but read-back failed: %w", err)
	}
	if id, ok := saved["manager"]; ok && id != manager {
		return errors.New("read-back came from a different manager")
	}
	if got, ok := saved[key]; !ok || got != after {
		return errors.New("read-back mismatch: setting change unconfirmed")
	}
	return nil
}

func settingsClient(hub, file string) (*hubclient.Client, error) {
	var token string
	if hub == "" && file == "" {
		var cfg struct {
			Listen string `json:"listen"`
			Token  string `json:"token"`
		}
		b, err := os.ReadFile(filepath.Join(identity.HomeDir(), "hub.json"))
		if err != nil || json.Unmarshal(b, &cfg) != nil || strings.TrimSpace(cfg.Token) == "" {
			return nil, errors.New("cannot load local hub settings, use --hub and --token-file")
		}
		if listen := identity.Getenv("PERSONA_LISTEN"); listen != "" {
			cfg.Listen = listen
		}
		hub, token = managerconf.CLIHubURL(cfg.Listen), cfg.Token
	} else {
		// Never forward a local owner credential to a caller-supplied URL.
		if hub == "" || file == "" {
			return nil, errors.New("supply --hub and --token-file together")
		}
		var err error
		token, err = hubclient.Token(file, "")
		if err != nil {
			return nil, errors.New("cannot read the hub token file")
		}
	}
	base, err := hubclient.BaseURL(hub)
	if err != nil {
		return nil, err
	}
	return hubclient.New(base, token, i18n.Terminal(), 10*time.Second), nil
}

func readSettings(ctx context.Context, c *hubclient.Client) (map[string]any, error) {
	var data map[string]any
	_, err := c.JSON(ctx, http.MethodGet, assistantPath, nil, profileLimit, &data)
	if err == nil && data == nil {
		err = hubclient.ErrResponse
	}
	return data, err
}
