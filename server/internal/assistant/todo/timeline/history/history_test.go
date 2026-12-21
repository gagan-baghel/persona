package history_test

import (
	"bytes"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/timeline/history"
	"github.com/nwverse/persona/server/internal/assistant/todo/timeline/timelinewire"
)

// Capture the pre-split reader's bytes, including empty entry lists, absent
// fields and fractional seconds. The listed ask keeps its original offset
// even though the entry times and time-based entry IDs use UTC.
func TestHistoryBytes(t *testing.T) {
	data, err := os.ReadFile("testdata/history.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Input    timelinewire.Input
		Expected json.RawMessage
	}
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			c.Input.Loc = time.FixedZone("east", 5*3600+30*60)
			got, err := json.Marshal(history.Derive(c.Input))
			if err != nil {
				t.Fatal(err)
			}
			var want bytes.Buffer
			if err := json.Compact(&want, c.Expected); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want.Bytes()) {
				t.Errorf("got  %s\nwant %s", got, want.Bytes())
			}
		})
	}
}
