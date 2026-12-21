package program

import (
	"context"
	"time"

	"github.com/nwverse/persona/sdk/go/mailwire"
	portable "github.com/nwverse/persona/server/extensions/mail"
)

type localScan struct {
	batch, budget int
	time          time.Duration
}
type pageFetch struct {
	batch   int
	reserve time.Duration
}

// Zero values select the extension defaults. Tests can override individual limits.
var defaultLocalScan localScan
var defaultPageFetch pageFetch

func (s *Service) ListMessages(ctx context.Context, opts ListOptions) (*ListResult, error) {
	out, err := s.imap().ListMessages(ctx, opts)
	return out, hostError(err)
}

func (s *Service) OpenArchive(cursor string) mailwire.Archive {
	return &archiveReader{portable.NewArchive(cursor, s.ListMessages, s.now()), s.imap()}
}

type archiveReader struct {
	*portable.Archive
	imap *portable.IMAP
}

func (r *archiveReader) GetMessage(ctx context.Context, account string, uid uint32, box string) (*MailMessage, error) {
	out, err := r.imap.GetMessage(ctx, account, uid, box, r.UIDValidity(MailAccountID(account), box))
	return out, hostError(err)
}
