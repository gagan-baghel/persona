package mail

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// The full decoded part contributes to its historical digest, even if the
// caller can only save a prefix. No more than the limit may reach disk.
func TestSpoolBudgetAndIdentity(t *testing.T) {
	const raw = "Content-Type: application/pdf\r\nContent-Disposition: attachment; filename=test.pdf\r\nContent-Transfer-Encoding: base64\r\n\r\nYWJj"
	for _, limit := range []int64{0, 1, 3} {
		var out bytes.Buffer
		got, err := spoolPart(strings.NewReader(raw), 1, &cappedSpool{file: &out, left: limit})
		if err != nil || got.Size != 3 || got.ID != "1-3bd1aca0ade7ef3d43d756d7297b1c7e47490af7a19959ac72b4cd74b4689d4d" || out.String() != "abc"[:limit] {
			t.Fatalf("limit %d: metadata %+v, spooled %d, %v", limit, got, out.Len(), err)
		}
	}
}

type failingSpool struct{ err error }

func (w failingSpool) Write([]byte) (int, error) { return 0, w.err }

func TestCappedSpoolReportsWriteFailures(t *testing.T) {
	want := errors.New("disk full")
	w := &cappedSpool{file: failingSpool{want}, left: 4}
	if _, err := w.Write([]byte("hello")); !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}
