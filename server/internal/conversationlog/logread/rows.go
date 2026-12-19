package logread

import (
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/conversationlog/logwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// ScanItem decodes the stored payload alongside its original size and completeness.
func ScanItem(rows pgx.Row) (logwire.Item, error) {
	var row logwire.Item
	var raw []byte
	if err := rows.Scan(&raw, &row.Complete, &row.SourceBytes); err != nil {
		return row, err
	}
	err := json.Unmarshal(raw, &row.Item)
	return row, err
}

// UserInputRowSafe reports whether a stored row retains the fields needed for input positions. Plain
// metadata can omit answer text, while highlights also inspect legacy supervision.
func UserInputRowSafe(row logwire.Item, plainMetadata bool) bool {
	return transcript.NavigationRowSafe(row, plainMetadata)
}

// Highlights consumes the candidates in source order while the caller holds its read snapshot.
func Highlights(rows pgx.Rows, pending, starred []string) (*transcript.CompactHighlightIndex, error) {
	index := transcript.NewCompactHighlightIndex(pending, starred)
	for rows.Next() {
		row, err := ScanItem(rows)
		if err != nil {
			return nil, err
		}
		if !UserInputRowSafe(row, false) {
			return nil, errors.New("incomplete highlight data")
		}
		index.Add([]proto.Item{row.Item})
	}
	return index, rows.Err()
}
