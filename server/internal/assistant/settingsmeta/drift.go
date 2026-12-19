package settingsmeta

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// schemaHash takes catalog entries already ordered by key. Neither defaults nor keys contain framing characters.
func schemaHash(entries []assistantwire.SettingMetadata) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d\n", assistantwire.SettingsMetadataSchemaVersion)
	for _, entry := range entries {
		fmt.Fprintf(h, "%s\t%s\n", entry.Key, entry.Default)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// Compare checks a client's view against the shipped catalog, without touching saved settings. Disabled callers
// and clients that send no view (including old clients) get no report. A different schema is not treated as drift.
func (s Sidecar) Compare(client *assistantwire.SettingsClientSchema) (*assistantwire.SettingsDrift, error) {
	if !s.enabled || client == nil {
		return nil, nil
	}
	if client.Schema != assistantwire.SettingsMetadataSchemaVersion {
		return nil, fmt.Errorf("unsupported settings schema version %d", client.Schema)
	}
	keys := make(map[assistantwire.SettingKey]assistantwire.SettingDefaultID, len(client.Keys))
	for _, entry := range client.Keys {
		if entry.Key == "" {
			return nil, errors.New("settings schema contains an empty key")
		}
		if _, duplicate := keys[entry.Key]; duplicate {
			return nil, errors.New("settings schema contains a duplicate key")
		}
		keys[entry.Key] = entry.Default
	}
	view := catalog()
	report := &assistantwire.SettingsDrift{CatalogHash: view.CatalogHash}
	for _, entry := range view.Entries {
		value, ok := keys[entry.Key]
		delete(keys, entry.Key)
		switch {
		case !ok:
			report.MissingKeys = append(report.MissingKeys, entry.Key)
		case value == "":
			report.UncheckedDefaults = append(report.UncheckedDefaults, entry.Key)
		case value != entry.Default:
			report.DefaultDriftKeys = append(report.DefaultDriftKeys, entry.Key)
		}
	}
	for key := range keys {
		report.ExtraKeys = append(report.ExtraKeys, key)
	}
	slices.Sort(report.ExtraKeys)
	return report, nil
}
