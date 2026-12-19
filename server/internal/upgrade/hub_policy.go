package upgrade

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

//go:embed hub-preflight.json
var publishedHubPolicy []byte

// PublishedHubPolicy is the release's explicit requirements. A format-only declaration also opts in to
// proving write compatibility after a database cutover without declaring another migration.
func PublishedHubPolicy() (json.RawMessage, error) {
	return compiledHubPolicy(publishedHubPolicy, HubMigrationRegistry())
}

func VerifyPublishedHubPolicy(declaration []byte) error {
	policy, err := ParseHubPolicy(declaration)
	if err != nil {
		return err
	}
	return policy.rules.verifyCompiled(publishedHubPolicy, HubMigrationRegistry())
}

func (rules hubPolicyWire) verifyCompiled(source []byte, registry Registry) error {
	compiled, err := compiledHubPolicy(source, registry)
	if err != nil {
		return err
	}
	declared, err := json.Marshal(rules)
	if err != nil {
		return err
	}
	if !bytes.Equal(declared, compiled) {
		return errors.New("candidate Hub preflight declaration does not match this build")
	}
	return nil
}

func compiledHubPolicy(source []byte, registry Registry) (json.RawMessage, error) {
	var rules hubPolicyWire
	if err := decodeDeclaration(source, &rules.hubRequirements); err != nil {
		return nil, err
	}
	if rules.Format != preflightFormat {
		return nil, errors.New("missing or unsupported compiled Hub preflight declaration")
	}
	rules.Client = clientRule{MinAppBuild: proto.MinAppBuild, MinClientProtocol: proto.MinClientProtocol}
	policy, err := rules.validate()
	if err != nil {
		return nil, err
	}
	if err := policy.checkMigrations(registry); err != nil {
		return nil, err
	}
	return json.Marshal(policy.rules)
}

const preflightFormat = 1
const preflightLimit = 64 << 10

// HubPolicy is an opt-in declaration from a pinned build. Its zero value needs no inventories or subprocess.
type HubPolicy struct{ rules hubPolicyWire }

type hubPolicyWire struct {
	hubRequirements
	Client clientRule `json:"client,omitzero"`
}

type hubRequirements struct {
	Format             int                 `json:"format"`
	HubFrom            int64               `json:"hub_from_generation,omitempty"`
	ManagerFrom        int64               `json:"manager_from_generation,omitempty"`
	Extensions         bool                `json:"extensions,omitempty"`
	RequiredCapability map[string][]string `json:"extension_capabilities,omitempty"`
	Retired            []retiredRule       `json:"retired,omitempty"`
	Config             []configRule        `json:"config,omitempty"`
}

type clientRule struct {
	MinAppBuild       int  `json:"min_app_build,omitempty"`
	MinClientProtocol int  `json:"min_client_protocol,omitempty"`
	CheckClientFloor  bool `json:"check_client_hub_floor,omitempty"`
}

type retiredRule struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Path      string `json:"config_path"`
	Extension string `json:"extension,omitempty"`
	Warn      bool   `json:"warning,omitempty"`
}

type configRule struct {
	Path       string `json:"path"`
	MinVersion int    `json:"min_version,omitempty"` // omitted: the key itself is incompatible
	Warn       bool   `json:"warning,omitempty"`
}

// Reject explicit null before encoding a release or interpreting a manifest.
// encoding/json otherwise silently turns a null predecessor into zero.
func decodeDeclaration(raw []byte, into any) error {
	if err := decodePreflight(raw, into); err != nil {
		return err
	}
	if bytes.Contains(raw, []byte("null")) {
		var fields struct {
			Hub     json.RawMessage `json:"hub_from_generation"`
			Manager json.RawMessage `json:"manager_from_generation"`
		}
		if json.Unmarshal(raw, &fields) != nil || string(fields.Hub) == "null" || string(fields.Manager) == "null" {
			return errors.New("invalid Hub preflight predecessor")
		}
	}
	return nil
}

func ParseHubPolicy(raw []byte) (HubPolicy, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("{}")) {
		return HubPolicy{}, nil
	}
	var rules hubPolicyWire
	if err := decodeDeclaration(raw, &rules); err != nil {
		return HubPolicy{}, err
	}
	return rules.validate()
}

func (rules hubPolicyWire) validate() (HubPolicy, error) {
	p := HubPolicy{rules}
	if (rules.Format != preflightFormat && (rules.Format != 0 || !p.Empty())) ||
		validatePredecessor(db.HubMigrationTrack(), rules.HubFrom) != nil || validatePredecessor(db.ManagerMigrationTrack(), rules.ManagerFrom) != nil ||
		rules.Client.MinAppBuild < 0 || rules.Client.MinClientProtocol < 0 {
		return HubPolicy{}, errors.New("invalid Hub preflight declaration")
	}
	for _, ref := range rules.Retired {
		if (ref.Kind != "api" && ref.Kind != "mcp") || ref.Name == "" || ref.Path == "" ||
			(ref.Extension != "" && !extension.ValidID(ref.Extension)) {
			return HubPolicy{}, errors.New("invalid retired API or MCP reference")
		}
	}
	for _, rule := range rules.Config {
		if rule.Path == "" || rule.MinVersion < 0 {
			return HubPolicy{}, errors.New("invalid configuration requirement")
		}
	}
	for id, capabilities := range rules.RequiredCapability {
		if !extension.ValidID(id) || len(capabilities) == 0 {
			return HubPolicy{}, errors.New("invalid extension capability requirement")
		}
	}
	return p, nil
}

// Declared reports whether the release opted in to the candidate preflight protocol.
func (p HubPolicy) Declared() bool { return p.rules.Format == preflightFormat }

func (p HubPolicy) Empty() bool {
	return p.rules.HubFrom == 0 && p.rules.ManagerFrom == 0 && !p.ReadsExtensions() && !p.ReadsClients() && len(p.rules.Retired) == 0 && len(p.rules.Config) == 0
}

func (p HubPolicy) WithClientFloors(app, protocol int) HubPolicy {
	p.rules.Client.MinAppBuild = max(p.rules.Client.MinAppBuild, app)
	p.rules.Client.MinClientProtocol = max(p.rules.Client.MinClientProtocol, protocol)
	return p
}

func (p HubPolicy) MigrationGenerations() (hubFrom, managerFrom int64) {
	return p.rules.HubFrom, p.rules.ManagerFrom
}

func (p HubPolicy) checkMigrations(registry Registry) error {
	for _, ref := range []struct {
		track db.MigrationTrack
		from  int64
	}{{db.HubMigrationTrack(), p.rules.HubFrom}, {db.ManagerMigrationTrack(), p.rules.ManagerFrom}} {
		if ref.from != 0 && !slices.ContainsFunc(registry.units, func(u MigrationUnit) bool {
			return u.migration.Track == ref.track && u.migration.FromGeneration == ref.from && u.RequiresStoppedBackup()
		}) {
			return errors.New("candidate declares a database migration it cannot execute")
		}
	}
	return nil
}

func (p HubPolicy) ReadsClients() bool { return p.rules.Client != (clientRule{}) }

func (p HubPolicy) ReadsExtensions() bool {
	if p.rules.Extensions || len(p.rules.RequiredCapability) != 0 {
		return true
	}
	for _, ref := range p.rules.Retired {
		if ref.Extension != "" {
			return true
		}
	}
	return false
}

func (p HubPolicy) ReadsHubConfig() bool {
	if len(p.rules.Config) != 0 {
		return true
	}
	for _, ref := range p.rules.Retired {
		if ref.Extension == "" {
			return true
		}
	}
	return false
}

func decodePreflight(raw []byte, into any) error {
	if len(raw) > preflightLimit || len(bytes.TrimSpace(raw)) == 0 || bytes.TrimSpace(raw)[0] != '{' {
		return errors.New("invalid Hub preflight object")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(into); err != nil || d.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("invalid Hub preflight JSON")
	}
	return nil
}
