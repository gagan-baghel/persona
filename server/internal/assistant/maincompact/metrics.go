package maincompact

import (
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

type postCompactMetrics struct {
	compactSeq   int64
	compactTS    time.Time
	maxSeq       int64
	steps        int
	bytes        int64
	outputTokens int64
	hasItemUsage bool
}

type usageKey struct {
	id    string
	model string
}

func itemEndSeq(it proto.Item) int64 {
	end := int64(it.Seq)
	if it.Fold != nil && int64(it.Fold.ThroughSeq) > end {
		end = int64(it.Fold.ThroughSeq)
	}
	return end
}

func lastSeqAtOrBefore(items []proto.Item, at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	var best int64
	for i := range items {
		it := items[i]
		ts := it.TS
		if it.Fold != nil && !it.Fold.Until.IsZero() {
			ts = it.Fold.Until
		}
		if ts.IsZero() || ts.After(at) {
			continue
		}
		if end := itemEndSeq(it); end > best {
			best = end
		}
	}
	return best
}

// measurePostCompactItems scans items from newest to oldest until floorSeq or the latest compaction notice,
// returning the compaction notice sequence/timestamp (0 if none was seen), highest item sequence on the page,
// distinct step count (including collapsed fold items), uncompacted byte volume, and post-boundary item output tokens.
func measurePostCompactItems(items []proto.Item, floorSeq int64) postCompactMetrics {
	var m postCompactMetrics
	for i := range items {
		if end := itemEndSeq(items[i]); end > m.maxSeq {
			m.maxSeq = end
		}
	}
	prevSeq := -1
	var seenUsage map[usageKey]struct{}
	addUsage := func(list []proto.TokenUsage) {
		if len(list) == 0 {
			return
		}
		m.hasItemUsage = true
		for _, u := range list {
			if u.Output <= 0 {
				continue
			}
			if u.ID != "" {
				if seenUsage == nil {
					seenUsage = map[usageKey]struct{}{}
				}
				k := usageKey{id: u.ID, model: u.Model}
				if _, dup := seenUsage[k]; dup {
					continue
				}
				seenUsage[k] = struct{}{}
			}
			m.outputTokens += u.Output
		}
	}
	stopIdx := -1
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		endSeq := itemEndSeq(it)
		if floorSeq > 0 && endSeq <= floorSeq {
			break
		}
		if isCompactionNoticeItem(it) {
			m.compactSeq = endSeq
			m.compactTS = it.TS
			stopIdx = i
			break
		}
		m.bytes += itemContentBytes(it)
		addUsage(it.Usage)
		if it.Fold != nil {
			addUsage(it.Fold.Usage)
		}
		if it.Fold != nil && it.Fold.Items > 1 {
			foldSteps := it.Fold.Items
			if floorSeq > 0 && int64(it.Seq) <= floorSeq {
				if tail := int(endSeq - floorSeq); tail < foldSteps {
					foldSteps = max(tail, 1)
				}
				m.steps += foldSteps
				prevSeq = it.Seq
				break
			}
			m.steps += foldSteps
			prevSeq = it.Seq
		} else if it.Seq != prevSeq {
			m.steps++
			prevSeq = it.Seq
		}
	}
	if m.compactSeq > 0 && !m.hasItemUsage {
		for i := stopIdx - 1; i >= 0; i-- {
			it := items[i]
			if len(it.Usage) > 0 || (it.Fold != nil && len(it.Fold.Usage) > 0) {
				m.hasItemUsage = true
				break
			}
		}
	}
	return m
}

func isCompactionNoticeItem(it proto.Item) bool {
	if it.Kind != proto.KindNotice {
		return false
	}
	return it.Compact != nil || it.Text == transcript.CompactedNotice || it.Text == transcript.CompactSummaryNotice
}

func itemContentBytes(it proto.Item) int64 {
	n := int64(len(it.Text))
	if int64(it.FullSize) > n {
		n = int64(it.FullSize)
	}
	n += int64(len(it.ToolInput)) + int64(len(it.ToolName))
	return n
}

// HasBoundary excludes older notices still present on the probe page.
func HasBoundary(items []proto.Item, since time.Time) bool {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if isCompactionNoticeItem(it) {
			return since.IsZero() || !it.TS.IsZero() && !it.TS.Before(since.Add(-time.Second))
		}
	}
	return false
}
