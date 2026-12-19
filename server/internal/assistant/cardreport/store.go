package cardreport

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
)

// Store is the narrow persistence seam the root Service supplies with its Postgres store.
type Store interface {
	PutTodoReport(context.Context, db.TodoReport) error
	TodoReportContent(context.Context, string, string) (db.TodoReport, error)
}

// MaxBytes bounds one persisted report document (2 MiB).
const MaxBytes = 2 << 20

// MIMEFor returns the stored content type for a report file name.
func MIMEFor(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "text/markdown; charset=utf-8"
	}
}
