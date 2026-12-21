package attentiondecay

import (
	"cmp"
	"context"
	"slices"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Stats reads the last 30 days of facts and never alters the store. Results are
// sorted by source key and kind. Pending presentations do not enter the ignore rate.
func (r Recorder) Stats(ctx context.Context) ([]assistantwire.AttentionDecayStats, error) {
	stats := []assistantwire.AttentionDecayStats{}
	if !r.enabled {
		return stats, nil
	}
	until := r.now().UTC()
	since := until.Add(-Retention)
	events, err := r.store.Events(ctx, since, until)
	if err != nil {
		return nil, err
	}
	type group struct {
		source assistantwire.AttentionDecaySourceKey
		kind   assistantwire.NotificationKind
	}
	byGroup := make(map[group]*assistantwire.AttentionDecayStats)
	for _, event := range events {
		if !valid(event) || event.At.Before(since) || event.At.After(until) {
			continue
		}
		key := group{event.SourceKey, event.Kind}
		n := byGroup[key]
		if n == nil {
			n = &assistantwire.AttentionDecayStats{SourceKey: event.SourceKey, Kind: event.Kind}
			byGroup[key] = n
		}
		switch event.Outcome {
		case assistantwire.AttentionDecayPresented:
			n.Presented++
		case assistantwire.AttentionDecayActed:
			n.Acted++
		case assistantwire.AttentionDecayDismissed:
			n.Dismissed++
		case assistantwire.AttentionDecayTimeout:
			n.Timeout++
		}
	}
	for _, n := range byGroup {
		ignored := n.Dismissed + n.Timeout
		if resolved := n.Acted + ignored; resolved > 0 {
			rate := float64(ignored) / float64(resolved)
			n.IgnoreRate = &rate
		}
		stats = append(stats, *n)
	}
	slices.SortFunc(stats, func(a, b assistantwire.AttentionDecayStats) int {
		return cmp.Or(cmp.Compare(a.SourceKey, b.SourceKey), cmp.Compare(a.Kind, b.Kind))
	})
	return stats, nil
}
