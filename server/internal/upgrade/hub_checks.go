package upgrade

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/proto"
)

// HubSnapshot holds only facts selected by an upgrade declaration. Credentials, configuration values, device
// identities and local paths stay with the installation that collected them.
type HubSnapshot struct{ data hubSnapshotWire }

type hubSnapshotWire struct {
	Build               int64                `json:"build"`
	Protocol            int                  `json:"protocol"`
	Extensions          []installedExtension `json:"extensions,omitempty"`
	Clients             []installedClient    `json:"clients,omitempty"`
	References          []bool               `json:"references,omitempty"`
	Config              []bool               `json:"config,omitempty"`
	DatabaseGenerations *databaseGenerations `json:"database_generations,omitempty"`
	DatabaseLedgers     *databaseLedgers     `json:"database_ledgers,omitempty"`
}

type databaseGenerations struct {
	Hub     int64 `json:"hub"`
	Manager int64 `json:"manager,omitempty"`
}

type databaseLedgers struct {
	Hub     *candidateLedger `json:"hub,omitempty"`
	Manager *candidateLedger `json:"manager,omitempty"`
}

type candidateLedger struct {
	db.MigrationCompatibilitySnapshot
	Receipts []candidateReceipt `json:"receipts,omitempty"`
}

type candidateReceipt struct {
	Generation int64  `json:"generation"`
	Unit       string `json:"unit"`
}

// RecordStartup adds history only for a real chain. Check the part-aware
// layout here, where it is visible without giving the candidate database access.
func (s *HubSnapshot) RecordStartup(track db.MigrationTrack, target int64, ledger db.MigrationLedger) error {
	facts := ledger.CompatibilitySnapshot(track)
	s.RequireDatabaseStartup(track, target, facts)
	if target-facts.Generation <= 1 || facts.Fresh {
		return nil
	}
	entry := db.ControlledMigration{Track: track, FromGeneration: facts.Generation}
	if !entry.Matches(ledger) {
		return db.ErrMigrationPrerequisite
	}
	l := s.data.DatabaseLedgers.forTrack(track)
	for _, receipt := range ledger.Receipts(track) {
		l.Receipts = append(l.Receipts, candidateReceipt{receipt.Generation, receipt.UnitID})
	}
	return nil
}

func (l *databaseLedgers) forTrack(track db.MigrationTrack) *candidateLedger {
	if track == db.ManagerMigrationTrack() {
		return l.Manager
	}
	return l.Hub
}

// RequireDatabaseStartup records the expected generation and ledger facts of an active track.
func (s *HubSnapshot) RequireDatabaseStartup(track db.MigrationTrack, generation int64, ledger db.MigrationCompatibilitySnapshot) {
	if s.data.DatabaseGenerations == nil {
		s.data.DatabaseGenerations = &databaseGenerations{}
		s.data.DatabaseLedgers = &databaseLedgers{}
	}
	switch track {
	case db.HubMigrationTrack():
		s.data.DatabaseGenerations.Hub, s.data.DatabaseLedgers.Hub = generation, &candidateLedger{MigrationCompatibilitySnapshot: ledger}
	case db.ManagerMigrationTrack():
		s.data.DatabaseGenerations.Manager, s.data.DatabaseLedgers.Manager = generation, &candidateLedger{MigrationCompatibilitySnapshot: ledger}
	}
}

// MigrationContractFindings checks the local SQL contract for an undeclared
// release. Expose each affected database once and keep SQL details local.
func MigrationContractFindings(check func(db.Sets) ([]db.MigrationContractViolation, error)) ([]proto.HubUpgradeCheck, error) {
	if check == nil {
		check = db.CheckEmbeddedMigrations
	}
	violations, err := check(db.AllSets)
	if err != nil {
		return nil, err
	}
	var checks []proto.HubUpgradeCheck
	for _, v := range violations {
		affected := proto.HubUpgradeAffectedHubDatabase
		if v.Part == "manager" {
			affected = proto.HubUpgradeAffectedManagerDatabase
		}
		checks = appendDatabaseBlock(checks, affected)
	}
	return checks, nil
}

func appendDatabaseBlock(checks []proto.HubUpgradeCheck, affected proto.HubUpgradeAffected) []proto.HubUpgradeCheck {
	for _, c := range checks {
		if c.Code == proto.HubUpgradeCodeDatabaseIncompatible && slices.Contains(c.Affected, affected) {
			return checks
		}
	}
	return append(checks, finding(DBCategory(), false, proto.HubUpgradeCodeDatabaseIncompatible, affected, proto.HubUpgradeNextStepReviewUpdate))
}

// BaselineDatabaseWriteChecks evaluates an artifact that has no candidate-side preflight declaration.
func (s HubSnapshot) BaselineDatabaseWriteChecks() []proto.HubUpgradeCheck {
	return s.data.DatabaseGenerations.checkWrites(func(_ db.MigrationTrack, generation int64) bool {
		return generation == db.BaselineGeneration
	})
}

func (g *databaseGenerations) checkWrites(writable func(db.MigrationTrack, int64) bool) []proto.HubUpgradeCheck {
	if g == nil {
		return nil
	}
	var checks []proto.HubUpgradeCheck
	for _, active := range []struct {
		track      db.MigrationTrack
		generation int64
		affected   proto.HubUpgradeAffected
	}{
		{db.HubMigrationTrack(), g.Hub, proto.HubUpgradeAffectedHubDatabase},
		{db.ManagerMigrationTrack(), g.Manager, proto.HubUpgradeAffectedManagerDatabase},
	} {
		if active.generation != 0 && !writable(active.track, active.generation) {
			checks = append(checks, finding(DBCategory(), false, proto.HubUpgradeCodeDatabaseIncompatible,
				active.affected, proto.HubUpgradeNextStepReviewUpdate))
		}
	}
	return checks
}

type installedExtension struct {
	ID       string `json:"id"`
	Enabled  bool   `json:"enabled"`
	Range    string `json:"persona_range,omitempty"`
	Protocol int    `json:"protocol,omitempty"`
	Runtime  bool   `json:"runtime,omitempty"`
}

type installedClient struct {
	Build          int  `json:"build,omitempty"`
	Protocol       int  `json:"protocol,omitempty"`
	MinHubProtocol int  `json:"min_hub_protocol,omitempty"`
	Active         bool `json:"active,omitempty"`
	Initiating     bool `json:"initiating,omitempty"`
}

func (p HubPolicy) NewSnapshot(build int64, protocol int) HubSnapshot {
	return HubSnapshot{hubSnapshotWire{Build: build, Protocol: protocol,
		References: make([]bool, len(p.rules.Retired)), Config: make([]bool, len(p.rules.Config))}}
}

func (s *HubSnapshot) AddClient(build, protocol, minHubProtocol int, active, initiating bool) {
	s.data.Clients = append(s.data.Clients, installedClient{build, protocol, minHubProtocol, active, initiating})
}

// ReadExtension records the installed engine requirements and matches explicitly named references in one enabled
// extension's settings. The full manifest and the settings never become part of the snapshot.
func (p HubPolicy) ReadExtension(s *HubSnapshot, id string, enabled bool, manifest, config json.RawMessage) error {
	if p.rules.Extensions || len(p.rules.RequiredCapability[id]) != 0 {
		if !extension.ValidID(id) {
			return nil
		}
		var m extension.Manifest
		if len(manifest) != 0 {
			if err := json.Unmarshal(manifest, &m); err != nil {
				return err
			}
		}
		if _, err := extension.ParseRange(m.Engines.Persona); m.Engines.Persona != "" && err != nil {
			return err
		}
		s.data.Extensions = append(s.data.Extensions, installedExtension{
			ID: id, Enabled: enabled, Range: m.Engines.Persona, Protocol: m.Engines.ExtensionProtocol, Runtime: m.Runtime != nil || m.Node != nil,
		})
	}
	if enabled {
		p.readReferences(s, id, config)
	}
	return nil
}

// ReadHubConfig records presence and version predicates for explicitly named keys. It never copies values out.
func (p HubPolicy) ReadHubConfig(s *HubSnapshot, config json.RawMessage) {
	p.readReferences(s, "", config)
	for i, rule := range p.rules.Config {
		current := configuredAt(config, rule.Path)
		if len(current) != 0 {
			var version int
			s.data.Config[i] = rule.MinVersion == 0 || json.Unmarshal(current, &version) != nil || version < rule.MinVersion
		}
	}
}

func (p HubPolicy) readReferences(s *HubSnapshot, extensionID string, config json.RawMessage) {
	for i, ref := range p.rules.Retired {
		if ref.Extension != extensionID || s.data.References[i] {
			continue
		}
		value := configuredAt(config, ref.Path)
		var name string
		var names []string
		s.data.References[i] = json.Unmarshal(value, &name) == nil && name == ref.Name ||
			json.Unmarshal(value, &names) == nil && slices.Contains(names, ref.Name)
	}
}

func configuredAt(root json.RawMessage, path string) json.RawMessage {
	for key := range strings.SplitSeq(path, ".") {
		var fields map[string]json.RawMessage
		if json.Unmarshal(root, &fields) != nil {
			return nil
		}
		root = fields[key]
	}
	return root
}

// Evaluate runs only the built-in checks named in the declaration.
func (p HubPolicy) Evaluate(s HubSnapshot) []proto.HubUpgradeCheck {
	var findings []proto.HubUpgradeCheck
	if p.rules.Extensions || len(p.rules.RequiredCapability) != 0 {
		findings = append(findings, p.checkExtensions(s.data)...)
	}
	if p.ReadsClients() {
		findings = append(findings, p.checkClients(s.data)...)
	}
	if len(p.rules.Retired) != 0 {
		findings = append(findings, p.checkRetired(s.data)...)
	}
	if len(p.rules.Config) != 0 {
		findings = append(findings, p.checkConfig(s.data)...)
	}
	return findings
}

func finding(cat Category, warn bool, code proto.HubUpgradeCode, affected proto.HubUpgradeAffected, action proto.HubUpgradeNextStep) proto.HubUpgradeCheck {
	severity := Blocking()
	if warn {
		severity = Warning()
	}
	return (CheckResult{category: cat, severity: severity, code: string(code)}).PublicFinding([]proto.HubUpgradeAffected{affected}, action)
}

func (p HubPolicy) checkExtensions(s hubSnapshotWire) []proto.HubUpgradeCheck {
	var results []proto.HubUpgradeCheck
	for _, ext := range s.Extensions {
		incompatible := false
		if p.rules.Extensions {
			_, err := extension.CheckEngines(&extension.Manifest{Engines: extension.Engines{Persona: ext.Range}}, s.Build)
			incompatible = err != nil || ext.Runtime && ext.Protocol != extension.Protocol
		}
		for _, feature := range p.rules.RequiredCapability[ext.ID] {
			incompatible = incompatible || !slices.Contains(proto.Features, feature)
		}
		if incompatible {
			results = append(results, finding(ExtensionCategory(), !ext.Enabled, proto.HubUpgradeCodeExtensionIncompatible,
				proto.HubUpgradeAffectedExtensions, proto.HubUpgradeNextStepUpdateExtension))
		}
	}
	return results
}

type ClientCompatibility struct{ reason string }

func ClientCompatible() ClientCompatibility { return ClientCompatibility{"compatible"} }
func ClientTooOld() ClientCompatibility     { return ClientCompatibility{"app_too_old"} }
func HubTooOld() ClientCompatibility        { return ClientCompatibility{"hub_too_old"} }

// ApplyAppBuildFloor reports whether the single MinAppBuild integer is compared
// with a client's native build number. The native platforms number builds on
// incompatible scales (iOS uses a 12-digit UTC timestamp, HarmonyOS a 7-digit
// value, Android a 6-digit version code), so one integer floor cannot span
// them until per-platform floors exist. Web serves the Hub-selected build and
// the hub CLI reports no native build (it sends no app-build header); both are
// exempt from the native build comparison. The protocol floor still applies.
func ApplyAppBuildFloor(platform string) bool {
	return !strings.EqualFold(strings.TrimSpace(platform), "web") &&
		!strings.EqualFold(strings.TrimSpace(platform), "cli")
}

func (p HubPolicy) CheckClient(hubProtocol, build, clientProtocol, minHubProtocol int, applyAppBuildFloor bool) ClientCompatibility {
	floors := p.rules.Client
	switch {
	// Either floor requires both declarations; ApplyAppBuildFloor exempts Web
	// and the CLI from the native build comparison.
	case (floors.MinClientProtocol > 0 || floors.MinAppBuild > 0) && (clientProtocol <= 0 || minHubProtocol <= 0),
		floors.MinClientProtocol > 0 && clientProtocol < floors.MinClientProtocol,
		applyAppBuildFloor && floors.MinAppBuild > 0 && build < floors.MinAppBuild:
		return ClientTooOld()
	case hubProtocol < minHubProtocol:
		return HubTooOld()
	default:
		return ClientCompatible()
	}
}

func IsClientIncompatibility(check proto.HubUpgradeCheck) bool {
	return check.Category == proto.HubUpgradeCategoryClient && check.Code == proto.HubUpgradeCodeClientIncompatible
}

func DecideHubUpgrade(checks []proto.HubUpgradeCheck, attempt *proto.HubUpgradeAttempt) proto.HubUpgradeRisk {
	if attempt != nil && attempt.Phase == proto.HubUpgradePhaseRecoveryBlocked {
		return proto.HubUpgradeRiskHardBlock
	}
	var risk proto.HubUpgradeRisk
	for _, check := range checks {
		switch {
		case IsClientIncompatibility(check):
			risk = proto.HubUpgradeRiskClientCompatWarning
		case check.Severity == proto.HubUpgradeSeverityBlocking:
			return proto.HubUpgradeRiskHardBlock
		}
	}
	return risk
}

func (p HubPolicy) checkClients(s hubSnapshotWire) []proto.HubUpgradeCheck {
	var initiating, active, offline bool
	for _, client := range s.Clients {
		if p.CheckClient(s.Protocol, client.Build, client.Protocol, client.MinHubProtocol, true) == ClientCompatible() {
			continue
		}
		switch {
		case client.Initiating:
			initiating = true
		case client.Active:
			active = true
		default:
			offline = true
		}
	}
	var results []proto.HubUpgradeCheck
	for _, group := range []struct {
		found bool
		kind  proto.HubUpgradeAffected
	}{
		{initiating, proto.HubUpgradeAffectedInitiatingClient},
		{active, proto.HubUpgradeAffectedActiveClients},
		{offline, proto.HubUpgradeAffectedOfflineClients},
	} {
		if group.found {
			results = append(results, finding(ClientCategory(), false, proto.HubUpgradeCodeClientIncompatible,
				group.kind, proto.HubUpgradeNextStepUpdateClient))
		}
	}
	return results
}

func (p HubPolicy) checkRetired(s hubSnapshotWire) []proto.HubUpgradeCheck {
	var results []proto.HubUpgradeCheck
	for i, used := range s.References {
		if !used {
			continue
		}
		rule := p.rules.Retired[i]
		affected := proto.HubUpgradeAffectedHubAPI
		if rule.Kind == "mcp" {
			affected = proto.HubUpgradeAffectedMcpTools
		}
		results = append(results, finding(APIMCPCategory(), rule.Warn, proto.HubUpgradeCodeAPIMcpChange,
			affected, proto.HubUpgradeNextStepReviewAPIMcp))
	}
	return results
}

func (p HubPolicy) checkConfig(s hubSnapshotWire) []proto.HubUpgradeCheck {
	var results []proto.HubUpgradeCheck
	for i, incompatible := range s.Config {
		if incompatible {
			results = append(results, finding(ConfigCategory(), p.rules.Config[i].Warn, proto.HubUpgradeCodeConfigurationIncompatible,
				proto.HubUpgradeAffectedConfiguration, proto.HubUpgradeNextStepReviewConfiguration))
		}
	}
	return results
}
