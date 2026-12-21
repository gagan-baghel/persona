package fleetstate_test

import (
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	"github.com/nwverse/persona/server/internal/closeout"
)

// row is one session's last words, as a decorated list reads them.
type row struct{ sid, text string }

// counted is an AskOf that counts its reads and answers what it read, so an answer kept from an earlier list tells
// itself apart from none.
type counted struct{ reads atomic.Int32 }

func (c *counted) askOf(text string) string {
	c.reads.Add(1)
	return "asks " + text
}

// readList reads one decorated list of machine, the whole list when complete, and returns its answers and the reads
// AskOf made for it.
func readList(m *fleetstate.Asks, c *counted, machine string, complete bool, list []row) ([]string, int) {
	before := c.reads.Load()
	r := m.Reader(machine, complete, c.askOf)
	var got []string
	for _, x := range list {
		got = append(got, r.Of(x.sid, x.text))
	}
	r.Done()
	return got, int(c.reads.Load() - before)
}

func answers(list []row) []string {
	var out []string
	for _, x := range list {
		out = append(out, "asks "+x.text)
	}
	return out
}

// A list's answers are always what its words ask now; only words that changed, appeared, or came back after a
// complete list forgot them are read again. A subset of a list forgets nothing.
func TestAsksReadOnlyChangedWords(t *testing.T) {
	var m fleetstate.Asks
	c := new(counted)
	first := []row{{"a", "Merge it?"}, {"b", "Should I push it?"}, {"c", "Done."}}
	for _, step := range []struct {
		name     string
		machine  string
		complete bool
		list     []row
		reads    int
	}{
		{"first list", "box", true, first, 3},
		{"the same list", "box", true, first, 0},
		{"a's words change", "box", true, []row{{"a", "Merged. Deploy?"}, first[1], first[2]}, 1},
		{"b goes", "box", true, []row{{"a", "Merged. Deploy?"}, first[2]}, 0},
		{"b comes back with the same words", "box", true, []row{{"a", "Merged. Deploy?"}, first[1], first[2]}, 1},
		{"one session twice takes turns", "box", true, []row{{"d", "Which one?"}, {"d", "All done."}}, 2},
		{"and again", "box", true, []row{{"d", "Which one?"}, {"d", "All done."}}, 2},
		{"another machine's sessions are its own", "mac", true, first, 3},
		{"a subset reads what it lacks", "mac", false, []row{{"a", "Merge it?"}, {"e", "Ready?"}}, 1},
		{"and forgets nothing", "mac", true, append(slices.Clone(first), row{"e", "Ready?"}), 0},
		{"the first machine kept its last list", "box", false, []row{{"d", "All done."}}, 0},
		{"but not the rows its last list dropped", "box", false, []row{{"a", "Merged. Deploy?"}, first[1], first[2]}, 3},
	} {
		got, reads := readList(&m, c, step.machine, step.complete, step.list)
		if reads != step.reads {
			t.Errorf("%s: AskOf ran %d times, want %d", step.name, reads, step.reads)
		}
		if want := answers(step.list); !slices.Equal(got, want) {
			t.Errorf("%s: answers %q, want %q", step.name, got, want)
		}
	}
}

// A complete list that ends while a later one is being read forgets nothing: the later one forgets the rows it did not
// read when it ends, those an earlier list read included.
func TestAsksLaterCompleteListForgets(t *testing.T) {
	var m fleetstate.Asks
	c := new(counted)
	readList(&m, c, "box", true, []row{{"a", "Merge it?"}, {"b", "Push it?"}})
	earlier := m.Reader("box", true, c.askOf)
	later := m.Reader("box", true, c.askOf)
	earlier.Of("a", "Merge it?")
	later.Of("b", "Push it?")
	earlier.Done()
	if _, reads := readList(&m, c, "box", false, []row{{"a", "Merge it?"}, {"b", "Push it?"}}); reads != 0 {
		t.Fatalf("an earlier list's end forgot %d rows", reads)
	}
	// The subset stamped both rows with the later list's round, so it forgets neither.
	later.Done()
	if _, reads := readList(&m, c, "box", false, []row{{"a", "Merge it?"}, {"b", "Push it?"}}); reads != 0 {
		t.Fatalf("the later list forgot %d rows a subset read during it", reads)
	}

	earlier = m.Reader("box", true, c.askOf)
	later = m.Reader("box", true, c.askOf)
	earlier.Of("a", "Merge it?")
	later.Of("b", "Push it?")
	earlier.Done()
	later.Done()
	if _, reads := readList(&m, c, "box", false, []row{{"b", "Push it?"}}); reads != 0 {
		t.Fatalf("the later list forgot the row it read (%d reads)", reads)
	}
	if _, reads := readList(&m, c, "box", false, []row{{"a", "Merge it?"}}); reads != 1 {
		t.Fatalf("the row only the earlier list read was read %d times after the later list ended, want 1", reads)
	}
}

// The zero reader reads every text afresh with closeout.AskOf and remembers nothing; a memo's reader with no AskOf of
// its own reads with closeout.AskOf.
func TestAsksReadWithCloseoutAskOf(t *testing.T) {
	const text = "Tests pass. Should I push it?"
	want := closeout.AskOf(text)
	if want == "" {
		t.Fatalf("closeout.AskOf(%q) asks nothing", text)
	}
	var zero fleetstate.AsksReader
	for range 2 {
		if got := zero.Of("a", text); got != want {
			t.Fatalf("zero reader: %q, want %q", got, want)
		}
	}
	zero.Done()

	var m fleetstate.Asks
	r := m.Reader("box", true, nil)
	if got := r.Of("a", text); got != want {
		t.Fatalf("no AskOf: %q, want %q", got, want)
	}
	r.Done()
	c := new(counted)
	if got, reads := readList(&m, c, "box", true, []row{{"a", text}}); reads != 0 || got[0] != want {
		t.Fatalf("the next list: %q after %d reads, want %q kept", got[0], reads, want)
	}
}

// The memo's lock is not held while AskOf reads: another list of the machine is read meanwhile.
func TestAsksReadOutsideTheLock(t *testing.T) {
	var m fleetstate.Asks
	other := make(chan string, 1)
	askOf := func(text string) string {
		go func() { other <- m.Reader("box", false, nil).Of("b", "Push it?") }()
		select {
		case got := <-other:
			if want := closeout.AskOf("Push it?"); got != want {
				t.Errorf("the other list's read: %q, want %q", got, want)
			}
		case <-time.After(10 * time.Second):
			t.Error("another list's read waited for AskOf to finish")
		}
		return "asks " + text
	}
	r := m.Reader("box", true, askOf)
	if got := r.Of("a", "Merge it?"); got != "asks Merge it?" {
		t.Fatalf("got %q", got)
	}
	r.Done()
}

// Lists of the same and of other machines are read at once (run with -race).
func TestAsksConcurrentLists(t *testing.T) {
	var m fleetstate.Asks
	c := new(counted)
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			machine := fmt.Sprintf("m%d", i%2)
			list := []row{{"a", "Merge it?"}, {"b", fmt.Sprintf("Push %d?", i%4)}}
			for range 20 {
				if got, _ := readList(&m, c, machine, i%3 != 0, list); !slices.Equal(got, answers(list)) {
					errs <- fmt.Sprintf("%s: %q, want %q", machine, got, answers(list))
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}
