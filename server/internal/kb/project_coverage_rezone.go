package kb

import "bytes"

// rezoneProjectCoverage stages both byte ranges before the timeline is replaced, so an interrupted
// rewrite can still verify coverage against the old file.
func (s *Store) rezoneProjectCoverage(slug string, old, rewritten []byte, starts, ends map[int64]int64) error {
	path := s.entityPath(KindProject, slug)
	var project Project
	exists, err := readJSON(path, &project)
	if err != nil || !exists {
		return err
	}
	oldTimeline := bytes.NewReader(old)
	changed := false
	for field, record := range project.FieldCoverage {
		if record.Cutoff == nil {
			continue
		}
		previous, valid := record.timelineRangeIn(oldTimeline, oldTimeline.Size())
		from, hasStart := starts[previous.From]
		through, hasEnd := ends[previous.Through]
		if !valid || !hasStart || !hasEnd || through < from {
			continue
		}
		span := projectTimelineRange{from, through, evidenceHash(rewritten[from:through])}
		if span == previous {
			continue
		}
		record = record.withTimelineRange(span)
		record.BeforeRezone = &previous
		project.FieldCoverage[field] = record
		changed = true
	}
	if changed {
		return s.writeProjectReplayMetadata(&project)
	}
	return nil
}
