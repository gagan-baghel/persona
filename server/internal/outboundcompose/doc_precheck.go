package outboundcompose

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// This file retains the neutral document-write ledger value record (the I6
// account+scope isolation data the adapter's DocWriteLedger persists) and the
// small Markdown/fence parsers shared by the authoritative doc eligibility
// gate and the Core visible-write airlock. The heavy deterministic proposal
// precheck heuristics (bare-ID/codename/rationale scans and their closed
// findings) were migrated to the optional proposal-brief module and removed
// from Core in Tracking #34534; Core now re-validates the provider candidate
// structurally instead of re-running those heuristics.

// DocWriteRecord is an immutable local write-ledger entry recording when a document was last
// written and by whom (agent vs human), enabling zero-RPC staleness checks without fetching remote
// document metadata.
type DocWriteRecord struct {
	docKey        string
	lastWrittenAt time.Time
	revision      string
	origin        visiblewrite.ProvenanceOrigin
	tool          string
}

// NewDocWriteRecord constructs an immutable DocWriteRecord.
func NewDocWriteRecord(
	docKey string,
	lastWrittenAt time.Time,
	revision string,
	origin visiblewrite.ProvenanceOrigin,
	tool string,
) DocWriteRecord {
	var ts time.Time
	if !lastWrittenAt.IsZero() {
		ts = lastWrittenAt.UTC()
	}
	return DocWriteRecord{
		docKey:        strings.TrimSpace(docKey),
		lastWrittenAt: ts,
		revision:      strings.TrimSpace(revision),
		origin:        origin,
		tool:          strings.TrimSpace(tool),
	}
}

func (r DocWriteRecord) DocKey() string                        { return r.docKey }
func (r DocWriteRecord) LastWrittenAt() time.Time              { return r.lastWrittenAt }
func (r DocWriteRecord) Revision() string                      { return r.revision }
func (r DocWriteRecord) Origin() visiblewrite.ProvenanceOrigin { return r.origin }
func (r DocWriteRecord) Tool() string                          { return r.tool }
func (r DocWriteRecord) Valid() bool {
	return r.docKey != "" && !r.lastWrittenAt.IsZero() && r.origin.Valid()
}

// parseFenceLine reports whether line opens or closes a CommonMark fenced code
// block and returns the fence character and run length.
func parseFenceLine(line string) (ch byte, n int, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	if trimmed[0] != '`' && trimmed[0] != '~' {
		return 0, 0, false
	}
	c := trimmed[0]
	i := 0
	for i < len(trimmed) && trimmed[i] == c {
		i++
	}
	if i < 3 {
		return 0, 0, false
	}
	// CommonMark backtick fences cannot contain backticks in the info string (inline code spans).
	if c == '`' && strings.ContainsRune(trimmed[i:], '`') {
		return 0, 0, false
	}
	return c, i, true
}

// parseMarkdownHeading parses an ATX heading ("# Title") and returns its level
// (1..6) and trimmed title.
func parseMarkdownHeading(line string) (level int, title string, ok bool) {
	trimmed := strings.TrimLeft(line, " \t")
	if !strings.HasPrefix(trimmed, "#") {
		return 0, "", false
	}
	i := 0
	for i < len(trimmed) && trimmed[i] == '#' {
		i++
	}
	if i == 0 || i > 6 || i >= len(trimmed) || (trimmed[i] != ' ' && trimmed[i] != '\t') {
		return 0, "", false
	}
	t := strings.TrimSpace(trimmed[i:])
	t = strings.TrimRight(t, "# \t")
	return i, strings.TrimSpace(t), true
}
