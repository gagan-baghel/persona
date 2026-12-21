package schedule

import (
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedulewatch"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// SourceMainReplyItems reads the handoff's answer from items, the main conversation after the
// handoff's prompt. A wake whose tool call belongs to the handoff or one of its continuations
// carries the handoff on. An unrelated wake cannot supply the answer.
//
// A different request (sourceOtherRequest) ends the handoff: a later wake for its background
// work answers in a conversation that has moved on. The reply is then the last words one of the
// handoff's own exchanges ended with before that request, even one that was still waiting on
// background work, and nothing more is awaited.
//
// Until then, background work counts across the handoff's exchanges, as runBackground counts a
// run's: a continuation for one of several tasks is still an interim answer. A Monitor reports
// events, not an end, so it is not awaited (schedulewatch.StartsBackground). Tool results still identify
// background work after its run is gone.
//
// A continuation that a matching wake started waits up to channel.HeldMost until its turn ends,
// even when the wake ended the last background work and no channel run is held: the short wait
// counts from the close and has usually passed by then. A continuation that ends without words
// falls back to the short wait.
//
// A turn ends at its turn_duration line. The assistant runs the main conversation headless
// (claude -p), and Claude Code writes no such line there, so the handoff's exchange also ends
// where what follows shows it did: a wake, or another request that was not queued mid-turn, is
// only taken once the turn before it is over. The exchange at the end of items ends when idle
// says the node lists the conversation as done (sourceSessionIdle), and only once it holds its
// words: the node can say a turn is over a moment before its last words are in the transcript.
func SourceMainReplyItems(items []proto.Item, heldThrough int, idle bool, sourceReportWait time.Duration) ([]proto.Item, time.Duration) {
	owned, start := true, 0
	wait := sourceReportWait
	var calls, background, reply, last []proto.Item
	// end closes the handoff's exchange items[start:stop], a turn that ended; seq is its last line.
	// tail: the end is only the conversation's idle state, which counts once the turn has words.
	end := func(stop, seq int, tail bool) {
		turn := items[start:stop]
		words := SourceTurnWords(turn)
		if tail && len(words) == 0 && channel.Stopped(turn) == "" {
			return
		}
		owned = false
		if len(words) != 0 {
			last = words
		}
		if len(background) != 0 || heldThrough >= 0 && (start == 0 || seq <= heldThrough) {
			return
		}
		reply = words
		if len(reply) != 0 || channel.Stopped(turn) != "" {
			wait = 0
		} else {
			wait = sourceReportWait
		}
	}
	// before is the line the exchange ending at items[i] last wrote.
	before := func(i int) int {
		if i > start {
			return items[i-1].Seq
		}
		return items[i].Seq
	}
	for i, it := range items {
		if it.Task != nil && schedulewatch.TaskEnded(it.Task.Status) {
			background = slices.DeleteFunc(background, func(launch proto.Item) bool {
				return LaunchedIn([]proto.Item{launch}, it.Task)
			})
		}
		if it.Wake {
			if owned {
				end(i, before(i), false)
			}
			if LaunchedIn(calls, it.Task) {
				owned, start = true, i+1
				reply, wait = nil, channel.HeldMost
			}
			continue
		}
		if sourceOtherRequest(it) {
			if owned && !it.Queued {
				end(i, before(i), false)
			}
			return last, 0
		}
		if !owned {
			continue
		}
		switch it.Kind {
		case proto.KindToolUse:
			calls = append(calls, it)
		case proto.KindToolResult:
			if !it.IsError && transcript.LaunchedBackgroundID(it.Text) != "" {
				calls = append(calls, it)
				if schedulewatch.StartsBackground(it.Text) {
					background = append(background, it)
				}
			}
		case TurnDurationKind:
			end(i+1, it.Seq, false)
		}
	}
	if owned && idle && len(items) > start {
		end(len(items), items[len(items)-1].Seq, true)
	}
	if len(reply) != 0 {
		return reply, 0
	}
	if len(background) != 0 || heldThrough >= 0 {
		return nil, channel.HeldMost
	}
	if owned && channel.Stopped(items[start:]) != "" {
		return nil, 0
	}
	return nil, wait
}

// sourceOtherRequest: a message put into the shared conversation after the handoff's prompt,
// typed, queued mid-turn or injected by Persona. Tool results, and the pictures a tool returns,
// are user lines in a transcript too, and a wake is a background task's notice.
func sourceOtherRequest(it proto.Item) bool {
	if it.Role != "user" || it.Wake {
		return false
	}
	return it.Kind == proto.KindText || it.Kind == proto.KindImage && it.ToolUseID == ""
}

// SourceTurnWords is the final answer of a turn known to have ended: its assistant text after the
// last tool call or result; none for a stopped turn.
func SourceTurnWords(items []proto.Item) []proto.Item {
	if channel.Stopped(items) != "" {
		return nil
	}
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if it.Kind == proto.KindToolUse || it.Kind == proto.KindToolResult || it.Role == "user" || it.Wake {
			items = items[i+1:]
			break
		}
	}
	return channel.Answer(items)
}
