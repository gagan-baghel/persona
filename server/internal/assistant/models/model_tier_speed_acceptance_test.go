package models

import (
	"strings"
	"testing"
)

func TestModelTierSpeedSummaryKeepsStandardModel11141(t *testing.T) {
	got := (ModelTier{Launcher: "codex", Model: "standard", Speed: "fast"}).Runs()
	if !strings.Contains(got, "standard") || !strings.Contains(got, "fast") {
		t.Fatalf("tier summary dropped a model named standard: %q", got)
	}
}
