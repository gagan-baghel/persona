// Package todocli provides terminal access to the owner's to-dos.
//
//persona:layer application
package todocli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/managerconf"
)

const maxHubConfigBytes = 1 << 20

type localHubConfig struct {
	Listen string `json:"listen"`
	Token  string `json:"token"`
}

const Usage = "  personad todo ls|show|new|note|decide|done|bind|unbind|bindings  (personad todo -h)"

const usage = `usage: personad todo ls [query] [--all] [--direction <name>]
       personad todo show [<id>] [--rounds N]
       personad todo new <title> [--note <text>] [--bind]
       personad todo note [<id>] (<text> | --stdin) [--replace]
       personad todo decide [<id>] <question> <decision> [--reason <text>]
       personad todo done [<id>] [--reopen]
       personad todo bind <id>
       personad todo unbind
       personad todo bindings
       [--json] [--hub URL] [--token-file PATH]
`

type options struct {
	command, hub, token, tokenFile, direction, note, reason, id string
	all, bind, replace, stdin, reopen, json                     bool
	rounds                                                      int
	args                                                        []string
}

var errArguments = errors.New("invalid arguments")

func (o *options) parse(args []string) error {
	f := flag.NewFlagSet(o.command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&o.json, "json", false, "")
	f.StringVar(&o.hub, "hub", os.Getenv("PERSONA_TODO_HUB"), "")
	f.StringVar(&o.tokenFile, "token-file", "", "")
	optionalID := false
	n := 0
	switch o.command {
	case "ls":
		f.BoolVar(&o.all, "all", false, "")
		f.StringVar(&o.direction, "direction", "", "")
	case "show":
		optionalID = true
		f.IntVar(&o.rounds, "rounds", 3, "")
	case "new":
		n = 1
		f.StringVar(&o.note, "note", "", "")
		f.BoolVar(&o.bind, "bind", false, "")
	case "note":
		optionalID = true
		f.BoolVar(&o.replace, "replace", false, "")
		f.BoolVar(&o.stdin, "stdin", false, "")
	case "decide":
		optionalID = true
		n = 2
		f.StringVar(&o.reason, "reason", "", "")
	case "done":
		optionalID = true
		f.BoolVar(&o.reopen, "reopen", false, "")
	case "bind":
		n = 1
	case "unbind", "bindings":
	default:
		return errArguments
	}
	// Resume flag parsing after each positional argument, respecting a literal --.
	for len(args) > 0 {
		if err := f.Parse(args); err != nil {
			return err
		}
		consumed := len(args) - f.NArg()
		if consumed > 0 && args[consumed-1] == "--" {
			o.args = append(o.args, f.Args()...)
			break
		}
		if f.NArg() == 0 {
			break
		}
		o.args = append(o.args, f.Arg(0))
		args = f.Args()[1:]
	}
	for _, a := range o.args {
		if strings.TrimSpace(a) == "" {
			return errArguments
		}
	}
	if o.command == "note" && !o.stdin {
		n = 1
	}
	if optionalID && len(o.args) == n+1 {
		o.id, o.args = o.args[0], o.args[1:]
	}
	if o.command == "ls" && len(o.args) == 1 {
		n = 1
	}
	if len(o.args) != n || o.rounds < 0 {
		return errArguments
	}
	if o.command == "bind" {
		o.id = o.args[0]
	}
	return nil
}

func Run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	lang := i18n.Terminal()
	help := clitext.Named(usage) + i18n.T(lang, "todo-cli.help")
	if len(args) == 0 {
		return clitext.UsageError(help)
	}
	o := options{command: args[0]}
	if len(args) == 1 && (clitext.IsHelpArg(args[0]) || args[0] == "help") {
		_, err := fmt.Fprintln(out, help)
		return err
	}
	if err := o.parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) && len(args) == 2 && clitext.IsHelpArg(args[1]) {
			_, err = fmt.Fprintln(out, help)
			return err
		}
		return clitext.UsageError(help)
	}
	if o.command == "bindings" || o.command == "unbind" {
		return local(o, out)
	}
	base, token, err := resolveHubConfig(o.hub, o.tokenFile, lang, help)
	if err != nil {
		return err
	}
	if o.stdin {
		b, err := io.ReadAll(io.LimitReader(in, maxBytes+1))
		if err != nil || len(b) > maxBytes || strings.TrimSpace(string(b)) == "" {
			return clitext.UsageError(help)
		}
		o.args = []string{strings.TrimRight(string(b), "\r\n")}
	}
	o.token = token
	client := hubclient.New(base, token, lang, 20*time.Second)
	var result strings.Builder
	err = o.execute(ctx, client, &result)
	if err != nil {
		if token != "" && strings.Contains(err.Error(), token) {
			return errors.New(strings.ReplaceAll(err.Error(), token, "[redacted]"))
		}
		return err
	}
	if strings.Contains(result.String(), token) {
		return hubclient.ErrResponse
	}
	_, err = io.WriteString(out, result.String())
	return err
}

func resolveHubConfig(rawHub, tokenFile string, lang i18n.Lang, help string) (*url.URL, string, error) {
	rawHub = strings.TrimSpace(rawHub)
	var base *url.URL
	var err error
	if rawHub != "" {
		base, err = hubclient.BaseURL(rawHub)
		if err != nil {
			return nil, "", clitext.UsageError(help)
		}
	}

	var token string
	if tokenFile != "" {
		token, err = hubclient.Token(tokenFile, "")
		if err != nil {
			return nil, "", errors.New(i18n.T(lang, "todo-cli.token"))
		}
	} else if strings.TrimSpace(os.Getenv("PERSONA_TODO_TOKEN")) != "" {
		token, err = hubclient.Token("", "PERSONA_TODO_TOKEN")
		if err != nil {
			return nil, "", errors.New(i18n.T(lang, "todo-cli.token"))
		}
	}

	// Only read local hub.json when URL is unset or points to loopback, so a local
	// master token is never sent to an arbitrary remote --hub URL.
	allowLocalConfig := base == nil || isLoopbackURL(base)
	if (base == nil || token == "") && allowLocalConfig {
		cfg, cfgErr := readLocalHubConfig(identity.HomeDir())
		if cfgErr != nil {
			if base == nil {
				return nil, "", clitext.UsageError(help)
			}
			return nil, "", errors.New(i18n.T(lang, "todo-cli.token"))
		}
		if base == nil {
			base, err = resolveLocalHubURL(cfg.Listen)
			if err != nil {
				return nil, "", clitext.UsageError(help)
			}
		}
		if token == "" {
			token, err = parseBoundedToken(cfg.Token)
			if err != nil {
				return nil, "", errors.New(i18n.T(lang, "todo-cli.token"))
			}
		}
	}

	if base == nil {
		return nil, "", clitext.UsageError(help)
	}
	if token == "" {
		return nil, "", errors.New(i18n.T(lang, "todo-cli.token"))
	}
	return base, token, nil
}

func readLocalHubConfig(homeDir string) (localHubConfig, error) {
	path := filepath.Join(homeDir, "hub.json")
	f, err := os.Open(path)
	if err != nil {
		return localHubConfig{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxHubConfigBytes+1))
	if err != nil || int64(len(data)) > maxHubConfigBytes {
		return localHubConfig{}, errors.New("cannot read local hub config")
	}
	var cfg localHubConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return localHubConfig{}, err
	}
	return cfg, nil
}

func resolveLocalHubURL(listen string) (*url.URL, error) {
	candidate := managerconf.CLIHubURL(listen)
	if u, err := hubclient.BaseURL(candidate); err == nil {
		return u, nil
	}
	// If listen named a non-loopback local interface address, dial loopback on the same port
	// so hubclient.BaseURL's loopback/HTTPS invariant holds.
	if _, port, err := net.SplitHostPort(strings.TrimSpace(listen)); err == nil && port != "" {
		if u, err := hubclient.BaseURL("http://" + net.JoinHostPort("127.0.0.1", port)); err == nil {
			return u, nil
		}
	}
	return hubclient.BaseURL("http://127.0.0.1:18660")
}

func isLoopbackURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseBoundedToken(raw string) (string, error) {
	const maxTokenBytes = 4096
	tok := strings.TrimSpace(raw)
	if len(raw) > maxTokenBytes || tok == "" ||
		strings.ContainsFunc(tok, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) {
		return "", errors.New("invalid token")
	}
	return tok, nil
}

func (o options) print(out io.Writer, value any, lines ...string) error {
	if o.json {
		return json.NewEncoder(out).Encode(value)
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(out, clitext.Inert(line)); err != nil {
			return err
		}
	}
	return nil
}
