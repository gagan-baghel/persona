package logread

import (
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/conversationlog"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
)

const MaxLogicalSeq = conversationlog.MaxLogicalSeq

var ErrSequenceOverflow = errors.New("conversation sequence exceeds the supported range")

// Seq translates a physical position or returns the same overflow as a segment switch.
func Seq(s logwire.Segment, source int) (int, error) {
	seq, ok := conversationlog.Seq(s.Offset, source)
	if !ok {
		return 0, ErrSequenceOverflow
	}
	return seq, nil
}

// Span projects the physical range a source actually covered.
func Span(s logwire.Segment, from, through int) (int, int, error) {
	if from < 0 || through < 0 {
		return 0, 0, errors.New("invalid source span")
	}
	span := conversationlog.NewRange(from, through).Span(s.FrozenEnd)
	a, err := Seq(s, span.From)
	if err != nil {
		return 0, 0, err
	}
	b, err := Seq(s, span.Through)
	return a, b, err
}

// Project copies reference-bearing fields, never mutating a shared runtime item.
// A retired tail stays in physical storage but is outside its frozen projection.
func Project(s logwire.Segment, it proto.Item, machine, session, history string) (proto.Item, bool, error) {
	if s.FrozenEnd != nil && it.Seq > *s.FrozenEnd {
		return proto.Item{}, false, nil
	}
	seq, err := Seq(s, it.Seq)
	if err != nil {
		return proto.Item{}, false, err
	}
	it.ID, it.Seq = s.ItemID(it.ID), seq
	if it.Image != nil {
		img := *it.Image
		img.SourceMachine = s.MachineID
		it.Image = &img
	}
	if s.Ordinal > 1 {
		if it.ToolUseID != "" {
			it.ToolUseID = s.ItemID(it.ToolUseID)
		}
		if it.SourceFingerprint != "" {
			it.SourceFingerprint = s.ItemID(it.SourceFingerprint)
		}
	}
	// turn_duration.user_item_id references the input item that opened the
	// round the duration closes. The round input's own id is projected above, so
	// the link must be projected with it or supervision round closure compares
	// a segment-prefixed start against a physical id and misses the close.
	// ItemID is identity for the first segment, so this is safe for every ordinal.
	if it.TurnDuration != nil && it.TurnDuration.UserItemID != "" {
		turnDuration := *it.TurnDuration
		turnDuration.UserItemID = s.ItemID(turnDuration.UserItemID)
		it.TurnDuration = &turnDuration
	}
	if it.Task != nil {
		task := *it.Task
		if task.ToolUseID != "" {
			task.ToolUseID = s.ItemID(task.ToolUseID)
		}
		if task.ExitCode != nil {
			code := *task.ExitCode
			task.ExitCode = &code
		}
		it.Task = &task
	}
	if it.Stored != nil {
		copy := *it.Stored
		copy.MachineID, copy.SessionID, copy.History, copy.ItemID = machine, session, history, it.ID
		it.Stored = &copy
	}
	if len(it.ToolViews) > 0 {
		it.ToolViews = slices.Clone(it.ToolViews)
	}
	if it.Fold != nil {
		copy := *it.Fold
		copy.ThroughSeq, err = Seq(s, copy.ThroughSeq)
		if err != nil {
			return proto.Item{}, false, err
		}
		copy.ThroughID = s.ItemID(copy.ThroughID)
		copy.Images = append([]proto.FoldImage(nil), copy.Images...)
		for i := range copy.Images {
			if copy.Images[i].ItemID != "" {
				copy.Images[i].ItemID = s.ItemID(copy.Images[i].ItemID)
				copy.Images[i].SourceMachine = s.MachineID
			}
			if copy.Images[i].ToolUseID != "" {
				copy.Images[i].ToolUseID = s.ItemID(copy.Images[i].ToolUseID)
			}
		}
		if len(copy.ToolViews) > 0 {
			copy.ToolViews = append([]proto.FoldToolView(nil), copy.ToolViews...)
			for i := range copy.ToolViews {
				if copy.ToolViews[i].ItemID != "" {
					copy.ToolViews[i].ItemID = s.ItemID(copy.ToolViews[i].ItemID)
				}
				if copy.ToolViews[i].ToolUseID != "" {
					copy.ToolViews[i].ToolUseID = s.ItemID(copy.ToolViews[i].ToolUseID)
				}
			}
		}
		copy.Tasks = append([]proto.FoldTaskSnapshot(nil), copy.Tasks...)
		for i := range copy.Tasks {
			copy.Tasks[i].SourceItemID = s.ItemID(copy.Tasks[i].SourceItemID)
			if copy.Tasks[i].SourceToolUseID != "" {
				copy.Tasks[i].SourceToolUseID = s.ItemID(copy.Tasks[i].SourceToolUseID)
			}
			copy.Tasks[i].SourceSeq, err = Seq(s, copy.Tasks[i].SourceSeq)
			if err != nil {
				return proto.Item{}, false, err
			}
		}
		if copy.LatestThinking != nil {
			projected, ok, e := Project(s, *copy.LatestThinking, machine, session, history)
			if e != nil {
				return proto.Item{}, false, e
			}
			copy.LatestThinking = nil
			if ok {
				copy.LatestThinking = &projected
			}
		}
		it.Fold = &copy
	}
	return it, true, nil
}
