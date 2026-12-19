package kb

import (
	"crypto/rand"
	"path/filepath"
	"strings"
)

type replaySummaryIntent struct {
	BeforeHash       string `json:"before_hash,omitempty"`
	BeforeGeneration string `json:"before_generation,omitempty"`
	TargetHash       string `json:"target_hash"`
}

func (s *Store) summaryGenerationPath(kind, id string) string {
	return filepath.Join(s.Dir, opReplayDir, "summary-generations", opIDReceiptSum(kind+"/"+id))
}

func (s *Store) beginUnkeyedSummaryWrite(kind, id string) error {
	return archiveWrite(s.summaryGenerationPath(kind, id), []byte("write:"+rand.Text()))
}

func replaySummaryBody(kind, summary string) []byte {
	if kind == KindTopic {
		return []byte(summary)
	}
	return []byte(strings.TrimSpace(summary) + "\n")
}

func (s *Store) saveInitialReplay(path, kind, id, summary string, receipt *opReplayEntry) error {
	if summary == "" || (kind != KindProject && kind != KindChat) {
		return saveOpReplay(path, *receipt)
	}
	if kind == KindProject {
		id = receipt.ProjectTarget.Slug
	}
	s.lockArchive()
	defer s.unlockArchive()
	old, exists, err := readRegularFileStrict(s.path(kind, id, "summary.md"))
	if err != nil {
		return err
	}
	generation, _, err := readRegularFileStrict(s.summaryGenerationPath(kind, id))
	if err != nil {
		return err
	}
	receipt.Summary = &replaySummaryIntent{
		BeforeHash:       replaySummaryHash(old, exists),
		BeforeGeneration: string(generation),
		TargetHash:       evidenceHash(replaySummaryBody(kind, summary)),
	}
	return saveOpReplay(path, *receipt)
}

func replaySummaryHash(body []byte, exists bool) string {
	if exists {
		return evidenceHash(body)
	}
	return ""
}

func (s *Store) reserveReplaySummary(kind, id string, edit replayMetadataEdit, old, next []byte, exists bool) (bool, error) {
	receipt := edit.receipt
	if receipt == nil {
		return false, ErrReplayCorruptReceipt
	}
	currentHash := replaySummaryHash(old, exists)
	targetHash := evidenceHash(next)
	intent := receipt.Summary
	if intent != nil && intent.TargetHash != targetHash {
		return false, ErrReplayCorruptReceipt
	}
	if receipt.Version == opReplayVersionWithBindings {
		if exists && currentHash != targetHash {
			return false, nil
		}
		intent = nil
	} else if intent == nil {
		return false, nil
	}

	path := s.summaryGenerationPath(kind, id)
	generationBytes, _, err := readRegularFileStrict(path)
	if err != nil {
		return false, err
	}
	generation := string(generationBytes)
	ownGeneration := "op:" + opIDReceiptSum(edit.opID)
	if intent == nil {
		intent = &replaySummaryIntent{BeforeHash: currentHash, BeforeGeneration: generation, TargetHash: targetHash}
		receipt.Version, receipt.Summary = opReplayVersion, intent
		if err := saveOpReplay(s.replayPath(edit.opID), *receipt); err != nil {
			return false, err
		}
	}
	if generation == ownGeneration {
		return currentHash == intent.BeforeHash || currentHash == targetHash, nil
	}
	if generation != intent.BeforeGeneration || currentHash != intent.BeforeHash {
		return false, nil
	}
	return true, archiveWrite(path, []byte(ownGeneration))
}
