package todohandoff

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// AddWorkspace records a successfully read workspace diff and projects it into the prompt.
func AddWorkspace(h *assistantwire.TodoContextHandoff, data *prompts.TodoContextHandoff, rev proto.GitReview) {
	h.DiffRef = &assistantwire.HandoffDiffRef{
		Scope: cmp.Or(rev.Scope, proto.ReviewUncommitted), Root: rev.Root, FileCount: len(rev.Files), Truncated: rev.Truncated,
		BaseHash: rev.Base.Hash, BaseShort: rev.Base.Short, BaseRef: rev.Base.Ref,
	}
	if rev.Head != nil {
		h.DiffRef.HeadHash, h.DiffRef.HeadShort, h.DiffRef.Branch = rev.Head.Hash, rev.Head.Short, rev.Head.Branch
		data.DiffHead, data.DiffBranch = cmp.Or(rev.Head.Short, rev.Head.Hash), rev.Head.Branch
	}
	data.DiffBase = handoffDiffBase(rev.Base)
	for _, f := range rev.Files {
		path := f.Path
		if f.OldPath != "" && f.OldPath != f.Path {
			path = f.OldPath + " -> " + path
		}
		line := f.Status + " " + path
		switch {
		case f.Refused:
			line += " [refused]"
		case f.Binary:
			line += " [binary]"
		case f.Added > 0 || f.Deleted > 0:
			line += fmt.Sprintf(" (+%d/-%d)", f.Added, f.Deleted)
		}
		data.DiffFiles = append(data.DiffFiles, line)
	}
	data.DiffTruncated = rev.Truncated
	if rev.Truncated {
		h.MissingSources = append(h.MissingSources, assistantwire.HandoffGap{
			Source: "git_diff", Reason: fmt.Sprintf("workspace diff was truncated at %d files", len(rev.Files)),
		})
	}
}

func handoffDiffBase(base proto.GitReviewBase) string {
	switch {
	case base.Empty:
		return "empty tree"
	case base.Short != "":
		return base.Short + " (" + cmp.Or(base.Ref, "HEAD") + ")"
	case base.Hash != "":
		return textfmt.Clip(base.Hash, 12) + " (HEAD)"
	default:
		return "HEAD"
	}
}

// DecisionSummary orders inherited decisions and bounds their prompt text.
func DecisionSummary(rows []db.TodoDecisionRow) []prompts.TodoContextDecision {
	slices.SortFunc(rows, func(a, b db.TodoDecisionRow) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	decisions := make([]prompts.TodoContextDecision, 0, len(rows))
	for _, r := range rows {
		by := "user"
		if r.Source == db.DecisionAgent || r.Source == db.DecisionOutcome {
			by = "agent"
		}
		decisions = append(decisions, prompts.TodoContextDecision{
			By: by, Question: textfmt.Clip(textfmt.OneLine(r.Question), 160), Choice: textfmt.Clip(textfmt.OneLine(r.Choice), 200), Reason: textfmt.Clip(textfmt.OneLine(r.Reason), 160),
		})
	}
	return decisions
}

// AddTranscript records the read result and pairs the supplied items with their source sequence numbers.
func AddTranscript(h *assistantwire.TodoContextHandoff, data *prompts.TodoContextHandoff, items []proto.Item, hasMore bool, history string, err error) (bool, []int) {
	if err != nil {
		h.MissingSources = append(h.MissingSources, assistantwire.HandoffGap{
			Source: "transcript", Reason: fmt.Sprintf("could not read predecessor transcript %s/%s: %s", h.SourceMachine, textfmt.Short(h.SourceSession.String()), textfmt.Clip(textfmt.OneLine(err.Error()), 120)),
		})
		return true, nil
	}
	if len(items) == 0 {
		h.MissingSources = append(h.MissingSources, assistantwire.HandoffGap{
			Source: "transcript", Reason: fmt.Sprintf("predecessor transcript %s/%s had no readable items", h.SourceMachine, textfmt.Short(h.SourceSession.String())),
		})
		return true, nil
	}
	r := assistantwire.HandoffSourceRange{
		MachineID: h.SourceMachine, SessionID: h.SourceSession, Agent: h.SourceAgent,
		FromSeq: items[0].Seq, ToSeq: items[len(items)-1].Seq, ItemCount: len(items), Truncated: hasMore, History: history,
	}
	seqs := make([]int, 0, len(items))
	for _, item := range items {
		if item.Seq > 0 && (r.FromSeq == 0 || item.Seq < r.FromSeq) {
			r.FromSeq = item.Seq
		}
		r.ToSeq = max(r.ToSeq, item.Seq)
		seqs = append(seqs, item.Seq)
	}
	slices.Sort(seqs)
	h.SourceRanges = append(h.SourceRanges, r)
	data.SourceRanges = append(data.SourceRanges, prompts.TodoContextSourceRange{
		MachineID: r.MachineID.String(), SessionID: r.SessionID.String(), Agent: r.Agent,
		FromSeq: r.FromSeq, ToSeq: r.ToSeq, ItemCount: r.ItemCount, Truncated: r.Truncated, History: r.History, Omitted: r.Omitted,
	})
	if hasMore {
		h.MissingSources = append(h.MissingSources, assistantwire.HandoffGap{
			Source: "transcript", Reason: fmt.Sprintf("earlier transcript items before seq %d were omitted (capped at latest %d items)", r.FromSeq, r.ItemCount),
		})
	}
	data.Files, data.Commands, data.Failed, data.RecentTurns, data.CommandResults = ExtractTranscriptWithResults(items)
	return hasMore, seqs
}

// OpeningPrompt returns the first user input preceding the retained range.
func OpeningPrompt(items []proto.Item, through int) (string, int) {
	_, _, _, turns := ExtractTranscript(items)
	for _, turn := range turns {
		if turn.Seq > 0 && turn.Seq < through && turn.Speaker == "user" {
			return turn.Text, turn.Seq
		}
	}
	return "", 0
}

// NewPrompt starts the snapshot input with the handoff metadata shown to the recipient.
func NewPrompt(h assistantwire.TodoContextHandoff, title, turnError string) prompts.TodoContextHandoff {
	return prompts.TodoContextHandoff{
		HandoffID: string(h.ID), OperationID: string(h.OperationID), TodoID: string(h.TodoID),
		TodoTitle: textfmt.Clip(textfmt.OneLine(title), 140),
		Strategy:  h.Strategy, Generator: h.Generator, SupersedesID: string(h.SupersedesID),
		SourceMachine: h.SourceMachine.String(), SourceSession: h.SourceSession.String(), SourceLauncher: h.SourceLauncher, SourceAgent: h.SourceAgent,
		TargetMachine: h.TargetMachine.String(), TargetLauncher: h.TargetLauncher, TargetAgent: h.TargetAgent,
		SourceModel: h.SourceModel, SourceTier: h.SourceTier, TargetModel: h.TargetModel, TargetTier: h.TargetTier,
		BriefRevision: h.BriefRevision, KnownFailure: textfmt.Clip(textfmt.OneLine(turnError), 240),
		DiffScope: proto.ReviewUncommitted,
	}
}

// RenderRecord applies the bounded snapshot to the handoff and preserves the source observations.
func RenderRecord(h assistantwire.TodoContextHandoff, data prompts.TodoContextHandoff, initialSource string, preserveOpening bool, options SnapshotOptions) assistantwire.TodoContextHandoff {
	for _, gap := range h.MissingSources {
		data.MissingSources = append(data.MissingSources, prompts.TodoContextGap(gap))
	}
	snapshot := RenderSnapshot(
		data,
		initialSource,
		TranscriptSourceHint(h.SourceMachine.String(), h.SourceSession.String()),
		preserveOpening,
		options,
	)
	budget, ranges := snapshot.Budget(), snapshot.SourceRanges()
	h.Summary = snapshot.Text()
	if !options.legacy {
		h.Budget = &budget
	}
	h.SourceRanges = make([]assistantwire.HandoffSourceRange, len(ranges))
	for i, span := range ranges {
		h.SourceRanges[i] = assistantwire.HandoffSourceRange{
			MachineID: wireids.MachineID(span.MachineID), SessionID: wireids.SessionID(span.SessionID), Agent: span.Agent,
			FromSeq: span.FromSeq, ToSeq: span.ToSeq, ItemCount: span.ItemCount, Truncated: span.Truncated, History: span.History, Omitted: span.Omitted,
		}
	}
	for _, gap := range snapshot.Gaps() {
		h.MissingSources = append(h.MissingSources, assistantwire.HandoffGap(gap))
	}
	h.SourceRanges, h.MissingSources = nonNilSlice(h.SourceRanges), nonNilSlice(h.MissingSources)
	return h
}
