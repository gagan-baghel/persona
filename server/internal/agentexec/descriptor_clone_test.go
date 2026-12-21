package agentexec_test

import (
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/agentexec"
	"github.com/nwverse/persona/server/internal/proto"
)

// richDescriptor builds a descriptor with every mutable reference field
// populated so the clone/boundary tests exercise slices, maps and the Package
// pointer, not only the fields the four built-ins currently set.
func richDescriptor() agentexec.DriverDescriptor {
	return agentexec.DriverDescriptor{
		Version: agentexec.DescriptorVersion,
		Identity: agentexec.Identity{
			Family:   agentexec.Family("rich"),
			Protocol: agentexec.ProtocolCLI,
		},
		Presentation: agentexec.Presentation{
			DisplayName: "Rich",
			Aliases:     []string{"rich-alias"},
			SearchTerms: []string{"rich-term"},
			Icon:        agentexec.IconRef{Kind: agentexec.IconKindBuiltin, Key: "rich"},
		},
		Vocabulary: agentexec.Vocabulary{
			PermissionModes:      []agentexec.PermissionMode{agentexec.PermissionModeDefault},
			ChatPermissionModes:  []agentexec.PermissionMode{agentexec.PermissionModePlan},
			InboxPermissionModes: []agentexec.PermissionMode{agentexec.PermissionModeBypass},
			EffortLevels:         []agentexec.EffortLevel{agentexec.EffortLevelLow},
			DefaultEffort:        agentexec.EffortLevelLow,
			ModeMapping: agentexec.ModeMapping{
				Permission: map[agentexec.PermissionMode]string{agentexec.PermissionModePlan: "read-only"},
				Effort:     map[agentexec.EffortLevel]string{agentexec.EffortLevelHigh: "high"},
			},
		},
		Runtime: agentexec.RuntimeProfile{
			WireProtocols: []proto.WireProtocol{proto.ProtocolAnthropicMessages},
			LiveSwitch:    []string{"model"},
			ModelFamilies: []string{"rich-family"},
		},
		Behaviors: agentexec.SessionBehaviors{
			TranscriptKinds: []agentexec.TranscriptKind{agentexec.TranscriptClaudeJSONL},
		},
		Package: &agentexec.PackageRef{Kind: agentexec.PackageBuiltin, Name: "rich-pkg", Version: "1.0"},
	}
}

// mutateAllNested writes through every reference field of d. If Clone did not
// deep-copy a field, the source descriptor's backing storage changes too.
func mutateAllNested(d *agentexec.DriverDescriptor) {
	d.Presentation.Aliases[0] = "MUTATED-ALIAS"
	d.Presentation.Aliases = append(d.Presentation.Aliases, "MUTATED-ALIAS-APPEND")
	d.Presentation.SearchTerms[0] = "MUTATED-TERM"
	d.Presentation.SearchTerms = append(d.Presentation.SearchTerms, "MUTATED-TERM-APPEND")

	d.Vocabulary.PermissionModes[0] = agentexec.PermissionModeBypass
	d.Vocabulary.ChatPermissionModes[0] = agentexec.PermissionModeBypass
	d.Vocabulary.InboxPermissionModes[0] = agentexec.PermissionModePlan
	d.Vocabulary.EffortLevels[0] = agentexec.EffortLevelUltra
	d.Vocabulary.ModeMapping.Permission[agentexec.PermissionModePlan] = "MUTATED"
	d.Vocabulary.ModeMapping.Permission[agentexec.PermissionModeAuto] = "MUTATED-NEW"
	d.Vocabulary.ModeMapping.Effort[agentexec.EffortLevelHigh] = "MUTATED"
	d.Vocabulary.ModeMapping.Effort[agentexec.EffortLevelUltra] = "MUTATED-NEW"

	d.Runtime.WireProtocols[0] = proto.ProtocolACPNative
	d.Runtime.LiveSwitch[0] = "MUTATED-SWITCH"
	d.Runtime.ModelFamilies[0] = "MUTATED-FAMILY"
	d.Behaviors.TranscriptKinds[0] = agentexec.TranscriptNone

	d.Package.Name = "MUTATED-PKG"
	d.Package.Version = "9.9"
}

func TestDriverDescriptorCloneDeepCopiesAllNestedFields(t *testing.T) {
	original := richDescriptor()
	baseline := original.Clone()

	cloned := original.Clone()
	mutateAllNested(&cloned)

	// The source must be byte-for-byte unchanged after mutating the clone.
	if !reflect.DeepEqual(original, baseline) {
		t.Fatalf("Clone shared nested storage with the source:\noriginal=%+v\nbaseline=%+v", original, baseline)
	}
	// The clone itself did take the mutations (sanity check the test writes).
	if cloned.Presentation.Aliases[0] != "MUTATED-ALIAS" {
		t.Fatal("mutation did not reach the clone")
	}
}

func TestTableDescriptorBoundariesIsolateCallerStorage(t *testing.T) {
	key := agentexec.AdapterKey{Family: agentexec.Family("rich"), Protocol: agentexec.ProtocolCLI}
	table := &agentexec.Table[agentexec.DriverDescriptor]{}

	input := richDescriptor()
	if err := table.Register(key, input); err != nil {
		t.Fatalf("register: %v", err)
	}
	// Mutating the caller's value after registration must not reach the table:
	// Register stores a deep copy.
	mutateAllNested(&input)

	got, ok := table.Lookup(key)
	if !ok {
		t.Fatal("lookup missing")
	}
	if got.Presentation.Aliases[0] != "rich-alias" {
		t.Fatalf("Register did not isolate the stored aliases: %v", got.Presentation.Aliases)
	}
	if got.Vocabulary.ModeMapping.Permission[agentexec.PermissionModePlan] != "read-only" {
		t.Fatalf("Register did not isolate the stored permission map: %v", got.Vocabulary.ModeMapping.Permission)
	}
	if got.Package.Name != "rich-pkg" {
		t.Fatalf("Register did not isolate the Package pointer: %+v", got.Package)
	}

	// Mutating a Lookup result must not corrupt later reads: Lookup returns a
	// deep copy as well.
	mutateAllNested(&got)
	again, ok := table.Lookup(key)
	if !ok {
		t.Fatal("second lookup missing")
	}
	if again.Presentation.Aliases[0] != "rich-alias" {
		t.Fatalf("Lookup result aliases alias the table: %v", again.Presentation.Aliases)
	}
	if again.Vocabulary.ModeMapping.Effort[agentexec.EffortLevelHigh] != "high" {
		t.Fatalf("Lookup result effort map aliases the table: %v", again.Vocabulary.ModeMapping.Effort)
	}
	if again.Runtime.WireProtocols[0] != proto.ProtocolAnthropicMessages {
		t.Fatalf("Lookup result wire protocols alias the table: %v", again.Runtime.WireProtocols)
	}
	if again.Package.Version != "1.0" {
		t.Fatalf("Lookup result Package aliases the table: %+v", again.Package)
	}
}

func TestDescriptorByFamilyReturnsIsolatedCopy(t *testing.T) {
	table := &agentexec.Table[agentexec.DriverDescriptor]{}
	d := richDescriptor()
	if err := table.Register(agentexec.AdapterKey{Family: d.Identity.Family, Protocol: d.Identity.Protocol}, d); err != nil {
		t.Fatalf("register: %v", err)
	}

	first, ok := agentexec.DescriptorByFamily(table, "rich-alias")
	if !ok {
		t.Fatal("family alias did not resolve")
	}
	mutateAllNested(&first)

	second, ok := agentexec.DescriptorByFamily(table, "rich")
	if !ok {
		t.Fatal("family did not resolve after mutation")
	}
	if second.Presentation.Aliases[0] != "rich-alias" {
		t.Fatalf("DescriptorByFamily returned shared alias storage: %v", second.Presentation.Aliases)
	}
	if second.Vocabulary.ModeMapping.Permission[agentexec.PermissionModePlan] != "read-only" {
		t.Fatalf("DescriptorByFamily returned shared map storage: %v", second.Vocabulary.ModeMapping.Permission)
	}
}
