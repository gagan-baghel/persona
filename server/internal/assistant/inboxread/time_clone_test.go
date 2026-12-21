package inboxread

import (
	"testing"
	"time"
)

func TestCloneTimeLocation(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skip(err)
	}
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, loc)
	type holder struct {
		At time.Time
		P  *time.Time
	}
	h := holder{At: at, P: &at}
	c := Clone(h)
	if !c.At.Equal(at) || c.At.Location().String() != "Asia/Shanghai" {
		t.Fatalf("time lost location: %+v", c.At)
	}
	if !c.P.Equal(at) || c.P.Location().String() != "Asia/Shanghai" {
		t.Fatalf("ptr time lost location")
	}
}
