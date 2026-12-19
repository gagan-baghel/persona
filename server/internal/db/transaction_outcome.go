package db

import (
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// commitRejected is only for an error from COMMIT itself. Either nothing was sent, or the server
// positively reported rollback. In particular, SQLSTATE 40003 means statement completion is unknown.
func commitRejected(err error) bool {
	var pgError *pgconn.PgError
	definite := errors.As(err, &pgError) && (strings.HasPrefix(pgError.Code, "23") ||
		strings.HasPrefix(pgError.Code, "40") && pgError.Code != "40003" || pgError.Code == "P0001" || pgError.Code == "25P02")
	return errors.Is(err, pgx.ErrTxCommitRollback) || definite || pgconn.SafeToRetry(err)
}
