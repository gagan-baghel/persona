package sessionspatch_test

import (
	"errors"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/assistant/sessionspatch"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestDeliveryRefreshesOnlyReplacedSource(t *testing.T) {
	for _, apart := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "separate"}[apart], func(t *testing.T) {
			var h sessionspatch.History
			// The Hub may mark both lists unknown while its manager remains online.
			first, second, third := new(byte), new(byte), new(byte)
			live, archived := 0, 0
			publish := func(machine string, gen *byte, complete bool, rows []proto.Session, fail string) {
				t.Helper()
				d, ok := h.Delivery(machine, gen, complete)
				if !ok {
					return
				}
				if !d.Begin(gen) {
					t.Fatal("rejected stable source")
				}
				archOK := !apart || h.TellArchived(machine, archiveread.Part{}, nil, func(string, []proto.Session) {}, func(event string, _ any) error {
					if event != assistantwire.EventFleetArchived {
						t.Fatalf("unexpected event %s", event)
					}
					if fail == "archive" {
						return errors.New("archive failed")
					}
					archived++
					return nil
				})
				event, _ := h.Prepare(assistantwire.FleetSessions{MachineID: wireids.MachineID(machine), Sessions: rows}, true)
				if event == "" {
					return
				}
				if event != assistantwire.EventFleetSessions {
					t.Fatalf("cross-connection patch %s", event)
				}
				if fail != "live" {
					live++
				}
				d.Finish(fail != "live" && archOK)
			}
			check := func(want, archives int) {
				t.Helper()
				if !apart {
					archives = 0
				}
				if live != want || archived != archives {
					t.Fatalf("live/archive %d/%d, want %d/%d", live, archived, want, archives)
				}
			}
			rows := sessionRows(30)
			publish("A", first, true, rows, "")
			publish("B", first, true, rows, "")
			publish("A", first, true, rows, "")
			check(2, 2)
			if _, ok := h.Delivery("A", second, false); ok {
				t.Fatal("replacement accepted a partial list")
			}
			d, ok := h.Delivery("A", second, true)
			if !ok || d.Begin(third) {
				t.Fatal("accepted a read crossing connections")
			}
			publish("A", first, true, rows, "")
			check(2, 2)
			publish("A", second, true, rows, "")
			publish("B", first, true, rows, "")
			publish("A", second, true, rows, "")
			check(3, 3)
			publish("A", third, true, []proto.Session{}, "live")
			publish("A", third, false, rows, "")
			check(3, 4)
			publish("A", third, true, []proto.Session{}, "")
			publish("A", third, true, []proto.Session{}, "")
			check(4, 5)
			if apart {
				publish("A", nil, true, []proto.Session{}, "archive")
				publish("A", nil, false, rows, "")
				check(5, 5)
				publish("A", nil, true, []proto.Session{}, "")
				check(6, 6)
			}
		})
	}
}

func TestDeliveryCompletesInitialPartialList(t *testing.T) {
	var h sessionspatch.History
	first, second := new(byte), new(byte)
	msg := assistantwire.FleetSessions{MachineID: "a", Sessions: sessionRows(4)}
	publish := func(generation *byte, complete bool, want string) {
		t.Helper()
		d, ok := h.Delivery("a", generation, complete)
		if !ok || !d.Begin(generation) {
			t.Fatal("unexpectedly rejected snapshot")
		}
		event, _ := h.Prepare(msg, true)
		if event != want {
			t.Fatalf("event %q, want %q", event, want)
		}
		if event != "" {
			d.Finish(true)
		}
	}
	publish(first, false, assistantwire.EventFleetSessions)
	if _, ok := h.Delivery("a", second, false); ok {
		t.Fatal("carried a partial source across reconnect")
	}
	publish(first, true, assistantwire.EventFleetSessions)
	publish(first, true, "")
	publish(second, true, assistantwire.EventFleetSessions)
	h.Reset()
	publish(first, true, assistantwire.EventFleetSessions)
}
