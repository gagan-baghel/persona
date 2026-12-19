package managerconf

import (
	"encoding/json"
	"os"
)

// machineAliasesKey is the optional top-level manager.json section: a map of a legacy logical machine id to the id
// that physically carries it. A hub migration can keep conversation rows whose machine_id is the old hub's local
// name while this manager's machine list only knows the new one; the devices layer resolves calls through the map.
const machineAliasesKey = "machine_aliases"

// MachineAliases reads that map from the manager's manager.json. A missing file/section or a malformed value
// yields nil (the default: no aliases); read/parse errors are logged through logf when given.
func MachineAliases(file string, logf func(string, ...any)) map[string]string {
	if file == "" {
		return nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		if !os.IsNotExist(err) && logf != nil {
			logf("manager.json %s: %v", machineAliasesKey, err)
		}
		return nil
	}
	o, err := ParseObject(raw)
	if err != nil {
		if logf != nil {
			logf("manager.json %s: %v", machineAliasesKey, err)
		}
		return nil
	}
	v, ok := o.Get(machineAliasesKey)
	if !ok || len(v) == 0 {
		return nil
	}
	var aliases map[string]string
	if err := json.Unmarshal(v, &aliases); err != nil {
		if logf != nil {
			logf("manager.json %s: %v", machineAliasesKey, err)
		}
		return nil
	}
	if len(aliases) == 0 {
		return nil
	}
	return aliases
}
