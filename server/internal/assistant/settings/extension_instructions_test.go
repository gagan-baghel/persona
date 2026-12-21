package settings

import "testing"

func TestExtensionInstructionsModeCatalog(t *testing.T) {
	entry := ManagerEntry(ExtensionInstructionsModeKey, []string{"get", "set"})
	if entry.Key != ExtensionInstructionsModeKey || entry.Title == "" || entry.About == "" {
		t.Fatalf("unexpected catalog entry: %+v", entry)
	}
	if CardTitleKeys[ExtensionInstructionsModeKey] != "title_extension_instructions_mode" {
		t.Fatalf("CardTitleKeys[%q] = %q", ExtensionInstructionsModeKey, CardTitleKeys[ExtensionInstructionsModeKey])
	}
}
