package kb

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
)

const replayMetadataKey = "_kb_applied_ops"

type replayMetadataEdit struct {
	opID        string
	step        string
	summary     string
	receipt     *opReplayEntry
	ownedFields []string
}

const (
	replayPrimary = "primary"
	replayLink    = "link"
	replayUnlink  = "unlink"
	replayAllow   = "allow"
	replayClaim   = "claim"
	replayProfile = "profile"
)

func (s *Store) writeProjectReplayMetadata(project *Project) error {
	path := s.entityPath(KindProject, project.Slug)
	var current map[string]json.RawMessage
	if _, err := readJSON(path, &current); err != nil {
		return err
	}
	fields := entityMap(project)
	if applied := current[replayMetadataKey]; applied != nil {
		fields[replayMetadataKey] = applied
	}
	return writeJSON(path, fields)
}

func withoutReplayMetadata(raw json.RawMessage) json.RawMessage {
	if !bytes.Contains(raw, []byte(replayMetadataKey)) && !bytes.Contains(raw, []byte(`\u`)) {
		return raw
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	if fields[replayMetadataKey] == nil {
		return raw
	}
	delete(fields, replayMetadataKey)
	projected, _ := json.MarshalIndent(fields, "", "  ")
	return projected
}

func searchableReplayText(path string, raw []byte) []byte {
	switch {
	case filepath.Ext(path) == ".json":
		return withoutReplayMetadata(raw)
	case filepath.Base(path) == "log.md" && bytes.Contains(raw, []byte(replayLogMarker)):
		lines := strings.Split(string(raw), "\n")
		for index, line := range lines {
			lines[index] = withoutReplayLogMarker(line)
		}
		return []byte(strings.Join(lines, "\n"))
	default:
		return raw
	}
}

func (edit replayMetadataEdit) stepKey() string {
	return opIDReceiptSum(edit.opID) + ":" + edit.step
}

func (edit replayMetadataEdit) applied(fields map[string]json.RawMessage) (bool, error) {
	if edit.opID == "" || fields[replayMetadataKey] == nil {
		return false, nil
	}
	operations, err := replayMetadataOperations(fields)
	if err != nil {
		return false, err
	}
	return operations[edit.stepKey()] || edit.step == replayPrimary && operations[opIDReceiptSum(edit.opID)], nil
}

func replayMetadataOperations(fields map[string]json.RawMessage) (map[string]bool, error) {
	operations := map[string]bool{}
	if raw := fields[replayMetadataKey]; raw != nil && (json.Unmarshal(raw, &operations) != nil || operations == nil) {
		return nil, ErrReplayCorruptReceipt
	}
	return operations, nil
}

func (edit replayMetadataEdit) mark(fields map[string]json.RawMessage) error {
	if edit.opID == "" {
		return nil
	}
	operations, err := replayMetadataOperations(fields)
	if err != nil {
		return err
	}
	operations[edit.stepKey()] = true
	fields[replayMetadataKey], _ = json.Marshal(operations)
	return nil
}

func (s *Store) primaryReplayApplied(kind, id string, update UserUpdate) (bool, error) {
	switch kind {
	case KindProject:
		id = update.projectTarget.Slug
	case KindRecording:
		id, _ = RecordingID(id)
	case KindChat, KindPerson, KindTopic, KindDoc, KindMeeting, KindEvent:
	default:
		return false, nil
	}
	if SafeID(id) == "" {
		return false, nil
	}
	var fields map[string]json.RawMessage
	if _, err := readRegularJSONStrict(s.entityPath(kind, id), &fields); err != nil {
		return false, err
	}
	return (replayMetadataEdit{opID: update.OpID, step: replayPrimary}).applied(fields)
}

func (s *Store) updateLinkedProjects(slugs []string, keyed bool, edit func(*Project) error) error {
	for _, slug := range slugs {
		var project *Project
		var found bool
		if keyed {
			var err error
			project, found, err = s.ProjectStrict(slug)
			if err != nil {
				return err
			}
			if found && project.Slug != slug {
				return ErrReplayCorruptReceipt
			}
		} else {
			project, found = s.Project(slug)
		}
		if found {
			if err := edit(project); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) personForUpdate(id string, keyed bool) (*Person, bool, error) {
	if keyed {
		return s.PersonStrict(id)
	}
	person, found := s.Person(id)
	return person, found, nil
}

func (s *Store) itemForUpdate(kind, id string, keyed bool) (*Item, bool, error) {
	if keyed {
		return s.ItemStrict(kind, id)
	}
	item, found := s.Item(kind, id)
	return item, found, nil
}

func (s *Store) prepareReplayMetadata(kind, id string, edit replayMetadataEdit, fields map[string]json.RawMessage) (bool, error) {
	if err := edit.mark(fields); err != nil {
		return false, err
	}
	if len(edit.ownedFields) > 0 && fields["provenance"] != nil {
		var provenance map[string]json.RawMessage
		if err := json.Unmarshal(fields["provenance"], &provenance); err != nil {
			return false, err
		}
		for _, field := range edit.ownedFields {
			delete(provenance, field)
		}
		if len(provenance) == 0 {
			delete(fields, "provenance")
		} else {
			fields["provenance"], _ = json.Marshal(provenance)
		}
	}
	if edit.summary == "" {
		return false, nil
	}
	path := s.path(kind, id, "summary.md")
	next := replaySummaryBody(kind, edit.summary)
	old, exists, err := readRegularFileStrict(path)
	if err != nil {
		return false, err
	}
	if kind == KindProject || kind == KindChat {
		proceed, err := s.reserveReplaySummary(kind, id, edit, old, next, exists)
		if err != nil || !proceed {
			return false, err
		}
	}
	changed := !bytes.Equal(old, next)
	if changed {
		if err := writeFile(path, next); err != nil {
			return false, err
		}
	}
	if kind == KindProject {
		var project Project
		raw, _ := json.Marshal(fields)
		if err := json.Unmarshal(raw, &project); err != nil {
			return false, err
		}
		if changed || project.FieldCoverage["summary"].ValueHash != evidenceHash(next) {
			project.recordProjectField("summary", string(next), UserWriter, "kb.update", nil)
			if project.OneLine != "" {
				project.OneLineNeedsReview = true
				if !taggingFieldLocked(&project.Tagging, "one_line") {
					project.Dirty = true
				}
			}
			edited := entityMap(&project)
			for _, field := range []string{"field_coverage", "one_line_needs_summary_review", "dirty"} {
				if value, present := edited[field]; present {
					fields[field] = value
				} else {
					delete(fields, field)
				}
			}
		}
	}
	return changed, nil
}
