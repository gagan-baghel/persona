package voice

import "testing"

func TestWindowsKeyCommandUsesPowerShell(t *testing.T) {
	p := Provider{ID: "fixture", KeyCommand: `[Console]::Out.WriteLine('synthetic-fixture')`}
	got, err := p.credential(t.Context())
	if err != nil || got != "synthetic-fixture" {
		t.Fatal("PowerShell credential fixture failed", err)
	}
}
