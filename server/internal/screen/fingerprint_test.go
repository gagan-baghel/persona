package screen

import "testing"

func TestProgressFingerprint(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		same                bool
	}{
		{"Claude spinner and counts",
			"❯ Fix the build\n\x1b[33m✶ Bootstrapping… (13s · ↓ 869 tokens)\x1b[0m\n  ⏵⏵ auto mode on",
			"❯ Fix the build\r\n\x1b[31m✻ Bootstrapping… (1m 14s · ↑ 1.2k tokens)\x1b[0m\n  ⏵⏵ auto mode on  \n", true},
		{"Codex working footer", "› Fix the build\n• Working (56s • esc to interrupt)",
			"› Fix the build\n◦ Working (01:01 • esc to interrupt)", true},
		{"Claude ASCII spinner frame", "✽ Bootstrapping… (14s · ↓ 869 tokens)", "* Bootstrapping… (15s · ↓ 963 tokens)", true},
		{"Braille spinner only", "⠋ 14s · 1,020 tokens", "⠹ 2m 16s · 1,201 tokens", true},
		{"spinner and byte rate", "* 00:12 · 1.2 MiB/s", "· 00:13 · 9.3 MB/s", true},
		{"clock and labeled counters", "⠸ Working (elapsed: 01:02:03 · tokens: 200 · 99 bytes)",
			"⠼ Working (elapsed: 01:02:04 · tokens: 300 · 11 KiB)", true},
		{"ANSI colors, OSC and cursor", "⠦ Working (5s)\nsee details",
			"\x1b[?25l⠙ Working (6s)\n\x1b]8;;https://example.com\x1b\\see details\x1b]8;;\x1b\\\x1b[?25h", true},
		{"substantive Codex tool output", "› Fix the build\n• Working (3s • esc to interrupt)",
			"› Fix the build\n• Ran go test\n  └ PASS\n• Working (4s • esc to interrupt)", false},
		{"substantive Claude error", "✽ Thinking… (4s)", "✢ Thinking… (5s)\n⎿ error: build failed", false},
		{"changed prompt", "❯ Fix the build\n✶ Thinking… (2s)", "❯ Fix the tests\n✳ Thinking… (3s)", false},
		{"changed code", "    return x * 2", "    return x / 2", false},
		{"changed indentation", "    run()", "        run()", false},
		{"changed log timestamp", "[12:34:15] connection established", "[12:34:16] connection established", false},
		{"changed command output with units", "Processed 12 bytes in 1s", "Processed 13 bytes in 2s", false},
		{"changed diff line with a timer literal", "+ timeout = 30s", "+ timeout = 60s", false},
		{"changed working status detail", "• Working (8s • reviewing changes)", "• Working (9s • applying changes)", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := ProgressFingerprint(tc.before), ProgressFingerprint(tc.after)
			if (before == after) != tc.same {
				t.Fatalf("fingerprints equal = %t, want %t", before == after, tc.same)
			}
		})
	}
}
