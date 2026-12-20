package cardpolicy

import (
	"testing"
	"time"
)

// The owner's question waits for good, another only until its recheck, a card asked again is looked at afresh, and an
// entry goes with its card.
func TestBook(t *testing.T) {
	var b Book
	asked, now := time.Unix(1000, 0), time.Unix(2000, 0)
	recheck := now.Add(5 * time.Minute)
	if b.Waits("c1", asked, now) {
		t.Fatal("the empty book has a question waiting")
	}
	b.Leave("owner", asked, true, recheck)
	b.Leave("other", asked, false, recheck)
	if !b.Waits("owner", asked, recheck.Add(time.Hour)) {
		t.Fatal("the owner's question stopped waiting")
	}
	if !b.Waits("other", asked, now) || b.Waits("other", asked, recheck) {
		t.Fatal("another's question did not wait exactly until its recheck")
	}
	if b.Waits("owner", asked.Add(time.Second), now) {
		t.Fatal("a card asked again counts as still waiting")
	}
	b.Keep(func(card string) bool { return card == "other" })
	if b.Waits("owner", asked, now) || !b.Waits("other", asked, now) {
		t.Fatal("Keep did not drop exactly the ended card")
	}
}
