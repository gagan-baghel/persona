package nodekit

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCompactParams(t *testing.T) {
	const command = "/compact keep decisions"
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("Other rules\nkeep decisions\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, text, dir  string
		localAgy, silent bool
		want             map[string]any
	}{
		{"native instructions", command, cwd, true, false,
			map[string]any{"session_id": "s", "text": "/compact", "compact_only": true}},
		{"custom instructions", "/compact keep dates", cwd, true, true,
			map[string]any{"session_id": "s", "text": "/compact keep dates", "compact_only": true, "silent_compaction": true}},
		{"missing rules", command, t.TempDir(), true, false,
			map[string]any{"session_id": "s", "text": command, "compact_only": true}},
		{"bare command", "/compact", cwd, true, false,
			map[string]any{"session_id": "s", "text": "/compact"}},
		{"other runtime", command, cwd, false, true,
			map[string]any{"session_id": "s", "text": command, "silent_compaction": true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := CompactParams("s", tc.text, tc.dir, tc.localAgy, tc.silent); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("CompactParams = %v, want %v", got, tc.want)
			}
		})
	}
}
