//go:build !persona_without_computer_use && !persona_core_only

package all

func init() { wantModules = append(wantModules, "computer-use") }
