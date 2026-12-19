package writers

import (
	"testing"
	"time"
)

func TestDayChunkHoursDST(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skip(err)
	}
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, la) // 01:00–02:00 comes twice that night
	lines := []minutesLine{{N: 1, At: 5400, Text: "一点半，夏令时"}, {N: 2, At: 9000, Text: "一点半，标准时"}}
	chunks := dayChunks(lines, start, la, 9600, nil) // to 01:40 PST
	if len(chunks) != 2 {
		t.Fatalf("chunks %+v", chunks)
	}
	if c := chunks[0]; c.end != 7200 || !c.finished || len(c.lines) != 1 {
		t.Errorf("01:00 PDT: %+v", c)
	}
	if c := chunks[1]; c.end != 9600 || c.finished || len(c.lines) != 1 {
		t.Errorf("01:00 PST: %+v", c)
	}
	if h := hourStart(start.Add(9000*time.Second), la); !h.Equal(start.Add(7200 * time.Second)) {
		t.Errorf("hourStart %v", h)
	}
}
