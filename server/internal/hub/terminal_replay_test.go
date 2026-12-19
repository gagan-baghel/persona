package hub

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"testing/synctest"
)

func TestTerminalReplaySnapshot(t *testing.T) {
	setTerminalLocalOutputTestEnv(t, "")
	synctest.Test(t, func(t *testing.T) {
		rig := newTerminalOutputTestRig(t, true, true)
		h := rig.hub
		controller, stranger := enClient(), enClient()
		controller.role, stranger.role = roleFull, roleFull
		h.terminalSubscribe(t.Context(), controller, "alias", "s1", "", 0, &termCtl{80, 24}, false)
		synctest.Wait()
		terminalOutputRead(t, rig.watches)
		terminalOutputRead(t, controller.out) // terminal_control active

		request := func(c *client, asked, epoch string, after int, status string, want ...int) {
			t.Helper()
			terminalOutputCommand(t, h, t.Context(), c, map[string]any{
				"type": "terminal_replay", "machine_id": asked, "session_id": "s1",
				"request_id": "snapshot", "epoch": epoch, "after_seq": after,
			})
			b := terminalOutputRead(t, c.out)
			var reply terminalReplayReply
			if err := json.Unmarshal(b, &reply); err != nil {
				t.Fatal(err)
			}
			if reply.Type != "terminal_replay" || reply.Status != status || reply.RequestID != "snapshot" ||
				reply.MachineID != asked || reply.SessionID != "s1" || reply.Frames == nil {
				t.Fatalf("unexpected replay reply %s", b)
			}
			var seqs []int
			for _, frame := range reply.Frames {
				if frame.Cols != 80 || frame.Rows != 24 || frame.Data != "eA==" {
					t.Fatalf("replay changed the frame %s", b)
				}
				seqs = append(seqs, frame.Seq)
			}
			if !slices.Equal(seqs, want) {
				t.Fatalf("replay sequences %v, want %v", seqs, want)
			}
			switch status {
			case terminalReplayGone:
				if reply.Epoch != "" || reply.EndSeq != 0 {
					t.Fatalf("gone replay disclosed a cursor %s", b)
				}
			default:
				if reply.Epoch != "e1" || reply.EndSeq != 8 {
					t.Fatalf("replay did not identify the snapshot end %s", b)
				}
			}
			if status == terminalReplayRebuild && !reply.Frames[0].Full {
				t.Fatal("rebuild did not start with a full frame")
			}
		}
		frame := func(seq int, full bool) {
			t.Helper()
			h.onTerminalFrame("m1", json.RawMessage(fmt.Sprintf(
				`{"session_id":"s1","epoch":"e1","seq":%d,"full":%t,"cols":80,"rows":24,"data":"eA=="}`, seq, full)))
			wantTerminalPacingFrame(t, controller, seq, full)
		}

		request(controller, "alias", "", 0, terminalReplayGone)
		frame(6, true)
		frame(7, false)
		frame(8, false)
		request(controller, "alias", "e1", 7, terminalReplayCaughtUp, 8)
		request(controller, "alias", "e1", 8, terminalReplayCaughtUp)
		request(controller, "alias", "e1", 5, terminalReplayCaughtUp, 6, 7, 8)
		request(controller, "alias", "old", 8, terminalReplayRebuild, 6, 7, 8)
		request(controller, "alias", "e1", 9, terminalReplayRebuild, 6, 7, 8)
		request(stranger, "alias", "e1", 7, terminalReplayGone)
		request(controller, "m1", "e1", 7, terminalReplayGone)
		frame(10, false) // a missing diff makes recovery from this cache unsafe
		request(controller, "alias", "e1", 8, terminalReplayGone)
		h.terms.mu.Lock()
		r := h.terms.relays[[2]string{"m1", "s1"}]
		if r.controller != controller || r.synced == nil || r.ctl != (termCtl{80, 24}) {
			t.Error("read-only replay changed terminal control")
		}
		h.terms.mu.Unlock()
		select {
		case <-rig.watches:
			t.Fatal("replay started a new watch")
		default:
		}
		terminalOutputNoCalls(t, rig.proofs)
		h.terminalUnsubscribe(controller, "alias", "s1")
		synctest.Wait()
		request(controller, "alias", "e1", 8, terminalReplayGone)
	})
}

func TestTerminalReplayDisabled(t *testing.T) {
	for _, value := range []string{"0", "false"} {
		t.Run(value, func(t *testing.T) {
			setTerminalLocalOutputTestEnv(t, value)
			synctest.Test(t, func(t *testing.T) {
				rig := newTerminalOutputTestRig(t, true, true)
				h, c := rig.hub, enClient()
				c.role = roleFull
				h.terminalSubscribe(t.Context(), c, "m1", "s1", "", 0, nil, false)
				synctest.Wait()
				terminalOutputRead(t, rig.watches)
				h.onTerminalFrame("m1", json.RawMessage(`{"session_id":"s1","epoch":"e1","seq":1,"full":true,"cols":80,"rows":24,"data":"eA=="}`))
				wantTerminalPacingFrame(t, c, 1, true)

				terminalOutputCommand(t, h, t.Context(), c, map[string]any{
					"type": "terminal_replay", "machine_id": "m1", "session_id": "s1",
					"request_id": "disabled", "epoch": "e1", "after_seq": 0,
				})
				raw := terminalOutputRead(t, c.out)
				var reply terminalReplayReply
				if err := json.Unmarshal(raw, &reply); err != nil {
					t.Fatal(err)
				}
				if reply.Type != "terminal_replay" || reply.RequestID != "disabled" || reply.Status != terminalReplayGone ||
					reply.Epoch != "" || reply.EndSeq != 0 || reply.Frames == nil || len(reply.Frames) != 0 {
					t.Fatalf("unexpected disabled replay reply %s", raw)
				}
			})
		})
	}
}
