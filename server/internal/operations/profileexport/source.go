package profileexport

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/owndb"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/managerconf"
	"github.com/nwverse/persona/server/internal/nodeclient"
)

type options struct {
	managerID, databaseURL, managerDatabaseURL string
	format, kbMode                             string
	includeTodos, includeExtensionData, dryRun bool
}

type Option func(*options)

func ManagerID(id string) Option    { return func(opts *options) { opts.managerID = id } }
func DatabaseURL(url string) Option { return func(opts *options) { opts.databaseURL = url } }
func ManagerDatabaseURL(url string) Option {
	return func(opts *options) { opts.managerDatabaseURL = url }
}
func Format(format string) Option      { return func(opts *options) { opts.format = format } }
func KBMode(mode string) Option        { return func(opts *options) { opts.kbMode = mode } }
func IncludeTodos(include bool) Option { return func(opts *options) { opts.includeTodos = include } }
func IncludeExtensionData(include bool) Option {
	return func(opts *options) { opts.includeExtensionData = include }
}
func DryRun(dry bool) Option { return func(opts *options) { opts.dryRun = dry } }

type source struct {
	home, kb, extensions, memory string
	managerURL, hubURL           string
	configured                   []configuredExtension
	assistant, ai                map[string]any
	inboxRules                   string
}

type configuredExtension struct {
	ID       string `json:"id"`
	Disabled bool   `json:"disabled"`
	Config   any    `json:"config"`
}

var projectKey = lazyre.New(`[^a-zA-Z0-9]`)

func discover(home string, opts options) (source, error) {
	if home == "" || !component(opts.managerID) {
		return source{}, errors.New("invalid Persona home or manager ID")
	}
	abs, err := filepath.Abs(home)
	if err != nil {
		return source{}, err
	}
	home, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return source{}, err
	}
	root, err := os.OpenRoot(home)
	if err != nil {
		return source{}, err
	}
	defer root.Close()
	managerDir := filepath.Join("managers", opts.managerID)
	managerFile := filepath.Join(managerDir, managerconf.File)
	for _, name := range []string{"managers", managerDir, managerFile} {
		if err := refuseLink(root, name); err != nil {
			return source{}, err
		}
	}
	var config struct {
		ID          string                `json:"id"`
		DatabaseURL string                `json:"database_url"`
		KBDir       string                `json:"kb_dir"`
		Extensions  []configuredExtension `json:"extensions"`
		Legacy      []configuredExtension `json:"plugins"`
		Assistant   map[string]any        `json:"assistant"`
		AI          map[string]any        `json:"ai"`
		Inbox       struct {
			Rules string `json:"rules"`
		} `json:"inbox"`
	}
	builtin := opts.managerID == assistantwire.AssistantID
	raw, err := root.ReadFile(managerFile)
	if err == nil {
		if json.Unmarshal(raw, &config) != nil {
			return source{}, errors.New("invalid manager.json")
		}
	} else if !builtin || !errors.Is(err, os.ErrNotExist) {
		return source{}, err
	}
	if config.ID != "" && config.ID != opts.managerID {
		return source{}, errors.New("manager.json belongs to another assistant")
	}
	result := source{home: home, configured: append(config.Extensions, config.Legacy...),
		assistant: fields(config.Assistant, "notes launcher machine memory_dreaming supervision_batch_minutes"),
		ai:        fields(config.AI, "model api reasoning_effort"), inboxRules: config.Inbox.Rules}
	base := filepath.Join(home, managerDir)
	if builtin {
		base = home
		result.kb = managerconf.KBDir(home)
		result.hubURL = cmp.Or(opts.databaseURL, identity.Getenv("PERSONA_DATABASE_URL"))
		if result.hubURL == "" {
			if err := refuseLink(root, "hub.json"); err != nil {
				return source{}, err
			}
			var hub struct {
				DatabaseURL string `json:"database_url"`
				Assistant   struct {
					External bool `json:"external"`
				} `json:"assistant"`
			}
			data, readErr := root.ReadFile("hub.json")
			if readErr == nil {
				if json.Unmarshal(data, &hub) != nil {
					return source{}, errors.New("invalid hub.json")
				}
				if hub.Assistant.External {
					return source{}, errors.New("run the export where the assistant is hosted")
				}
				result.hubURL = hub.DatabaseURL
			} else if !errors.Is(readErr, os.ErrNotExist) {
				return source{}, readErr
			}
		}
		result.managerURL = opts.managerDatabaseURL
		if result.managerURL == "" {
			result.managerURL, err = owndb.BuiltinDatabaseNow(home, result.hubURL)
			if err != nil {
				return source{}, errors.New("cannot resolve the built-in assistant database")
			}
		}
	} else {
		result.managerURL = cmp.Or(opts.managerDatabaseURL, config.DatabaseURL)
		if result.managerURL == "" {
			return source{}, errors.New("no database for the selected assistant")
		}
		result.kb = cmp.Or(strings.TrimSpace(config.KBDir), "data")
		if !filepath.IsAbs(result.kb) {
			if !filepath.IsLocal(result.kb) {
				return source{}, errors.New("knowledge path leaves the selected manager")
			}
			result.kb = filepath.Join(base, result.kb)
		}
		if kb := resolved(result.kb); within(home, kb) && !within(base, kb) { // home and base are resolved
			return source{}, errors.New("knowledge path belongs to another manager")
		}
	}
	result.extensions = filepath.Join(base, "extensions")
	userHome, err := os.UserHomeDir()
	if err != nil {
		return source{}, err
	}
	cwd := filepath.Join(home, identity.AssistantDirName(opts.managerID))
	result.memory = filepath.Join(nodeclient.ClaudeDir(userHome), "projects", projectKey.ReplaceAllString(cwd, "-"), "memory")
	return result, nil
}

func component(name string) bool {
	return filepath.IsLocal(name) && name != "." && !strings.ContainsAny(name, "/\\\x00\r\n") && !credentialText.MatchString(name)
}

func refuseLink(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return errors.New("symbolic link in profile source")
	}
	return nil
}
